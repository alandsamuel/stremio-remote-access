// Package launcher starts Stremio with a loopback debug port, or reports why it cannot.
package launcher

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

const (
	processName   = "stremio-shell-ng.exe"
	debugEnvKey   = "WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS"
	pollInterval  = 250 * time.Millisecond
	httpTimeout   = 2 * time.Second
	jsonListLimit = 1 << 20

	detachedProcess       = 0x00000008
	createNewProcessGroup = 0x00000200
)

// ErrRestartNeeded means Stremio is already running without the debug port.
// The launcher never kills it.
var ErrRestartNeeded = errors.New("stremio is running without the debug port")

var (
	processRunning = defaultProcessRunning
	startProcess   = defaultStart
	checkPort      = defaultCheckPort
	sleep          = defaultSleep
)

// Status reports whether the debug port answers and whether Stremio is running.
// It never starts or stops anything.
func Status(ctx context.Context, debugAddr string) (portUp, processIsRunning bool, err error) {
	addr, _, err := loopbackHostPort(debugAddr)
	if err != nil {
		return false, false, err
	}
	portUp, err = checkPort(ctx, addr)
	if err != nil {
		return false, false, err
	}
	processIsRunning, err = processRunning()
	if err != nil {
		return portUp, false, err
	}
	return portUp, processIsRunning, nil
}

// Ensure makes the debug port reachable. If Stremio is already running without
// it, Ensure returns ErrRestartNeeded. Otherwise it starts exePath and waits
// until the port is up or ctx is done.
func Ensure(ctx context.Context, exePath, debugAddr string) error {
	addr, port, err := loopbackHostPort(debugAddr)
	if err != nil {
		return err
	}
	up, err := checkPort(ctx, addr)
	if err != nil {
		return err
	}
	if up {
		return nil
	}
	running, err := processRunning()
	if err != nil {
		return err
	}
	if running {
		return ErrRestartNeeded
	}
	if err := startProcess(exePath, port); err != nil {
		return err
	}
	return waitPort(ctx, addr)
}

func waitPort(ctx context.Context, addr string) error {
	for {
		up, err := checkPort(ctx, addr)
		if err != nil && ctx.Err() != nil {
			return ctx.Err()
		}
		if up {
			return nil
		}
		if err := sleep(ctx, pollInterval); err != nil {
			return err
		}
	}
}

func defaultCheckPort(ctx context.Context, debugAddr string) (bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+debugAddr+"/json", nil)
	if err != nil {
		return false, err
	}
	client := &http.Client{Timeout: httpTimeout}
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		return false, nil
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, jsonListLimit))
	return resp.StatusCode == http.StatusOK, nil
}

func defaultSleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func childEnv(base []string, port string) []string {
	out := make([]string, 0, len(base)+1)
	prefix := debugEnvKey + "="
	for _, e := range base {
		if len(e) >= len(prefix) && strings.EqualFold(e[:len(prefix)], prefix) {
			continue
		}
		out = append(out, e)
	}
	return append(out, prefix+"--remote-debugging-port="+port)
}

func stremioCmd(exePath, port string) *exec.Cmd {
	cmd := exec.Command(exePath)
	cmd.Dir = filepath.Dir(exePath)
	cmd.Env = childEnv(os.Environ(), port)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: detachedProcess | createNewProcessGroup,
	}
	return cmd
}

func defaultStart(exePath, port string) error {
	cmd := stremioCmd(exePath, port)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("launcher: start %s: %w", exePath, err)
	}
	return cmd.Process.Release()
}
