// Command stremio-remote lets a phone on the same network control Stremio on this PC.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"stremio-remote/internal/autostart"
	"stremio-remote/internal/cdp"
	"stremio-remote/internal/config"
	"stremio-remote/internal/contract"
	"stremio-remote/internal/launcher"
	"stremio-remote/internal/library"
	"stremio-remote/internal/navigator"
	"stremio-remote/internal/pairing"
	"stremio-remote/internal/playback"
	"stremio-remote/internal/server"
	"stremio-remote/internal/tray"
	"stremio-remote/web/dashboard"
	"stremio-remote/web/phone"
)

const (
	debugPort       = 9222
	launchTimeout   = time.Minute
	requestTimeout  = 20 * time.Second
	shutdownTimeout = 3 * time.Second
	networkRetry    = 2 * time.Second
	logFileName     = "remote.log"
)

// errRestart ends the program to start it again, which also reads the settings again.
var errRestart = errors.New("restart")

func main() {
	host := flag.String("host", "", "address phones use to reach this PC (default: detected)")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, quit := context.WithCancelCause(ctx)
	defer quit(nil)
	err := run(ctx, quit, *host)
	if errors.Is(context.Cause(ctx), errRestart) {
		err = startAgain()
	}
	if err != nil {
		os.Exit(1)
	}
}

// startAgain runs after everything is closed, because a second program next to this one would find the ports taken.
func startAgain() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	return exec.Command(exe, os.Args[1:]...).Start()
}

func run(ctx context.Context, quit context.CancelCauseFunc, host string) (err error) {
	path, err := config.DefaultPath()
	if err != nil {
		return err
	}
	logFile, err := logTo(filepath.Join(filepath.Dir(path), logFileName))
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			log.Print(err)
		}
		_ = logFile.Close()
	}()
	store, err := config.Load(path)
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	settings := store.Settings()
	debugAddr := loopback(debugPort)

	dashboardListener, err := net.Listen("tcp4", loopback(settings.DashboardPort))
	if err != nil {
		// Usually a second start. It then only opens Stremio, the way the first start did.
		log.Printf("Port %d is taken, most likely because Stremio Remote already runs. Only opening Stremio.", settings.DashboardPort)
		return openStremio(ctx, settings.StremioPath, debugAddr, false)
	}
	defer dashboardListener.Close()
	phoneListener, err := net.Listen("tcp4", ":"+strconv.Itoa(settings.PhonePort))
	if err != nil {
		return fmt.Errorf("phone port: %w", err)
	}
	defer phoneListener.Close()

	closeTray := showTray(ctx, quit, "http://"+loopback(settings.DashboardPort))
	defer closeTray()

	// ponytail: the address is detected once. Restart the program after the PC gets a new one.
	if host == "" {
		if host, err = waitForAddress(ctx, lanAddress, networkRetry); err != nil {
			return err
		}
	}
	pair, err := pairing.New(store, "http://"+net.JoinHostPort(host, strconv.Itoa(settings.PhonePort)))
	if err != nil {
		return err
	}
	defer func() {
		if err := pair.Close(); err != nil {
			log.Printf("save devices: %v", err)
		}
	}()

	page := cdp.New(debugAddr)
	defer page.Close()
	player := playback.New(page)
	status := statusReporter{
		player: player,
		pair:   pair,
		probe:  func(ctx context.Context) (bool, bool, error) { return launcher.Status(ctx, debugAddr) },
		ports:  settings,
	}

	// Uses the program's context: a phone that disconnects must not leave Stremio ended but not started.
	open := func(restart bool) error {
		err := openStremio(ctx, settings.StremioPath, debugAddr, restart)
		if err != nil && !errors.Is(err, contract.ErrRestartNeeded) {
			log.Print(err)
			return contract.ErrUnavailable
		}
		return err
	}
	closeStremio := func() error {
		ctx, cancel := context.WithTimeout(ctx, requestTimeout)
		defer cancel()
		if err := launcher.Close(ctx); err != nil {
			log.Print(err)
			return contract.ErrUnavailable
		}
		return nil
	}
	phoneServer := newServer(server.NewPhone(player, library.New(page), navigator.New(page, page), pair, open, phone.Files))
	dashboardServer := newServer(server.NewDashboard(pair, status.report, open, closeStremio, dashboard.Files))
	failed := make(chan error, 2)
	go func() { failed <- phoneServer.Serve(phoneListener) }()
	go func() { failed <- dashboardServer.Serve(dashboardListener) }()
	go func() {
		if err := openStremio(ctx, settings.StremioPath, debugAddr, false); err != nil && ctx.Err() == nil {
			log.Print(err)
		}
	}()
	log.Printf("Pair a phone at http://%s", loopback(settings.DashboardPort))

	select {
	case <-ctx.Done():
	case err = <-failed:
	}
	shutdown, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	_ = phoneServer.Shutdown(shutdown)
	_ = dashboardServer.Shutdown(shutdown)
	return err
}

// showTray adds the tray icon. The returned function removes it, or Windows would keep showing it.
func showTray(ctx context.Context, quit context.CancelCauseFunc, dashboardURL string) (closeTray func()) {
	items := []tray.Item{
		{Label: "Open Stremio Remote", Action: func() {
			if err := openBrowser(dashboardURL); err != nil {
				log.Printf("open dashboard: %v", err)
			}
		}},
		{Label: "Start with Windows", Checked: autostart.Enabled, Action: toggleAutostart},
		{},
		{Label: "Restart", Action: func() { quit(errRestart) }},
		{Label: "Quit", Action: func() { quit(nil) }},
	}
	ctx, cancel := context.WithCancel(ctx)
	closed := make(chan struct{})
	go func() {
		defer close(closed)
		if err := tray.Run(ctx, "Stremio Remote", items); err != nil {
			log.Print(err)
		}
	}()
	return func() {
		cancel()
		<-closed
	}
}

func toggleAutostart() {
	var err error
	if autostart.Enabled() {
		err = autostart.Disable()
	} else {
		err = autostart.Enable(os.Args[1:])
	}
	if err != nil {
		log.Print(err)
	}
}

// openBrowser uses a helper process, because ShellExecute would keep about 15 MB of Windows code loaded in this one.
func openBrowser(url string) error {
	cmd := exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

func openStremio(ctx context.Context, exePath, debugAddr string, restart bool) error {
	ctx, cancel := context.WithTimeout(ctx, launchTimeout)
	defer cancel()
	if err := launcher.Ensure(ctx, exePath, debugAddr, restart); err != nil {
		return fmt.Errorf("open Stremio: %w", err)
	}
	return nil
}

func newServer(handler http.Handler) *http.Server {
	return &http.Server{
		// Starting an episode can wait 8 s for addons. The limit also ends calls into a frozen Stremio.
		Handler:           http.TimeoutHandler(handler, requestTimeout, `{"error":"timed out"}`),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      requestTimeout + 10*time.Second,
		IdleTimeout:       time.Minute,
		MaxHeaderBytes:    8 << 10,
	}
}

func loopback(port int) string {
	return net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
}

// logTo also writes the log to a file, because the program is built without a console window.
// ponytail: the file is never trimmed. Each start adds a line or two, so that takes years to matter.
func logTo(path string) (*os.File, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("log folder: %w", err)
	}
	file, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, fmt.Errorf("log file: %w", err)
	}
	// The file goes first: without a console, writing to stderr fails and ends the chain.
	log.SetOutput(io.MultiWriter(file, os.Stderr))
	return file, nil
}

// waitForAddress asks again until there is a network: at sign-in the PC may not have one yet.
func waitForAddress(ctx context.Context, lookup func() (string, error), retry time.Duration) (string, error) {
	for attempt := 0; ; attempt++ {
		host, err := lookup()
		if err == nil {
			return host, nil
		}
		if attempt == 0 {
			log.Printf("Waiting: %v", err)
		}
		select {
		case <-ctx.Done():
			return "", err
		case <-time.After(retry):
		}
	}
}

// lanAddress returns the address of the adapter that leads to the network. Dialing UDP sends nothing.
func lanAddress() (string, error) {
	conn, err := net.Dial("udp4", "192.0.2.1:9")
	if err != nil {
		return "", fmt.Errorf("no network found, connect this PC or pass -host: %w", err)
	}
	defer conn.Close()
	return conn.LocalAddr().(*net.UDPAddr).IP.String(), nil
}
