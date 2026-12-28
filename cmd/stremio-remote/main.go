// Command stremio-remote lets a phone on the same network control Stremio on this PC.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"stremio-remote/internal/cdp"
	"stremio-remote/internal/config"
	"stremio-remote/internal/launcher"
	"stremio-remote/internal/library"
	"stremio-remote/internal/navigator"
	"stremio-remote/internal/pairing"
	"stremio-remote/internal/playback"
	"stremio-remote/internal/server"
	"stremio-remote/web/dashboard"
	"stremio-remote/web/phone"
)

const (
	debugPort       = 9222
	launchTimeout   = time.Minute
	requestTimeout  = 20 * time.Second
	shutdownTimeout = 3 * time.Second
)

func main() {
	host := flag.String("host", "", "address phones use to reach this PC (default: detected)")
	flag.Parse()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, *host); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context, host string) error {
	path, err := config.DefaultPath()
	if err != nil {
		return err
	}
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
		return openStremio(ctx, settings.StremioPath, debugAddr)
	}
	defer dashboardListener.Close()
	phoneListener, err := net.Listen("tcp4", ":"+strconv.Itoa(settings.PhonePort))
	if err != nil {
		return fmt.Errorf("phone port: %w", err)
	}
	defer phoneListener.Close()

	// ponytail: the address is detected once. Restart the program after the PC gets a new one.
	if host == "" {
		if host, err = lanAddress(); err != nil {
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

	phoneServer := newServer(server.NewPhone(player, library.New(page), navigator.New(page, page), pair, phone.Files))
	dashboardServer := newServer(server.NewDashboard(pair, status.report, dashboard.Files))
	failed := make(chan error, 2)
	go func() { failed <- phoneServer.Serve(phoneListener) }()
	go func() { failed <- dashboardServer.Serve(dashboardListener) }()
	go func() {
		if err := openStremio(ctx, settings.StremioPath, debugAddr); err != nil && ctx.Err() == nil {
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

func openStremio(ctx context.Context, exePath, debugAddr string) error {
	ctx, cancel := context.WithTimeout(ctx, launchTimeout)
	defer cancel()
	err := launcher.Ensure(ctx, exePath, debugAddr)
	if errors.Is(err, launcher.ErrRestartNeeded) {
		return errors.New("Stremio was opened without remote control. Close it, then start Stremio Remote again")
	}
	if err != nil {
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

// lanAddress returns the address of the adapter that leads to the network. Dialing UDP sends nothing.
func lanAddress() (string, error) {
	conn, err := net.Dial("udp4", "192.0.2.1:9")
	if err != nil {
		return "", fmt.Errorf("no network found, connect this PC or pass -host: %w", err)
	}
	defer conn.Close()
	return conn.LocalAddr().(*net.UDPAddr).IP.String(), nil
}
