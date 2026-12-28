package launcher

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

func withHooks(t *testing.T) {
	t.Helper()
	origProc, origStart, origPort, origSleep := processRunning, startProcess, checkPort, sleep
	t.Cleanup(func() {
		processRunning, startProcess, checkPort, sleep = origProc, origStart, origPort, origSleep
	})
}

func TestEnsurePortAlreadyUp(t *testing.T) {
	withHooks(t)
	started := false
	checkPort = func(context.Context, string) (bool, error) { return true, nil }
	processRunning = func() (bool, error) { t.Fatal("process check unused"); return false, nil }
	startProcess = func(string, string) error { started = true; return nil }
	if err := Ensure(context.Background(), `C:\Stremio\stremio-shell-ng.exe`, "127.0.0.1:19222"); err != nil {
		t.Fatal(err)
	}
	if started {
		t.Fatal("started Stremio while the port was already up")
	}
}

func TestEnsureRestartNeeded(t *testing.T) {
	withHooks(t)
	checkPort = func(context.Context, string) (bool, error) { return false, nil }
	processRunning = func() (bool, error) { return true, nil }
	startProcess = func(string, string) error { t.Fatal("must not start"); return nil }
	err := Ensure(context.Background(), `C:\Stremio\stremio-shell-ng.exe`, "127.0.0.1:19222")
	if !errors.Is(err, ErrRestartNeeded) {
		t.Fatalf("got %v, want ErrRestartNeeded", err)
	}
}

func TestEnsureStartsAndWaits(t *testing.T) {
	withHooks(t)
	up := false
	started := 0
	parentBefore := os.Getenv(debugEnvKey)
	checkPort = func(context.Context, string) (bool, error) { return up, nil }
	processRunning = func() (bool, error) { return false, nil }
	startProcess = func(exe, port string) error {
		started++
		if exe == "" || port != "19222" {
			t.Fatalf("start(%q, %q)", exe, port)
		}
		return nil
	}
	sleep = func(context.Context, time.Duration) error {
		up = true
		return nil
	}
	if err := Ensure(context.Background(), `C:\Stremio\stremio-shell-ng.exe`, "127.0.0.1:19222"); err != nil {
		t.Fatal(err)
	}
	if started != 1 {
		t.Fatalf("started = %d, want 1", started)
	}
	if os.Getenv(debugEnvKey) != parentBefore {
		t.Fatal("debug variable leaked into the parent environment")
	}
}

func TestEnsureStartError(t *testing.T) {
	withHooks(t)
	checkPort = func(context.Context, string) (bool, error) { return false, nil }
	processRunning = func() (bool, error) { return false, nil }
	startProcess = func(string, string) error { return errors.New("boom") }
	err := Ensure(context.Background(), `C:\Stremio\stremio-shell-ng.exe`, "127.0.0.1:19222")
	if err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("got %v, want start error", err)
	}
}

func TestEnsureRejectsNonLoopback(t *testing.T) {
	withHooks(t)
	startProcess = func(string, string) error { t.Fatal("must not start"); return nil }
	err := Ensure(context.Background(), `C:\Stremio\stremio-shell-ng.exe`, "8.8.8.8:19222")
	if err == nil || !strings.Contains(err.Error(), "loopback") {
		t.Fatalf("got %v, want loopback rejection", err)
	}
}

func TestStatusNeverStarts(t *testing.T) {
	withHooks(t)
	startProcess = func(string, string) error { t.Fatal("Status must not start"); return nil }
	checkPort = func(context.Context, string) (bool, error) { return false, nil }
	processRunning = func() (bool, error) { return true, nil }
	portUp, running, err := Status(context.Background(), "127.0.0.1:19222")
	if err != nil {
		t.Fatal(err)
	}
	if portUp || !running {
		t.Fatalf("portUp=%v running=%v", portUp, running)
	}
}

func TestStatusPortUp(t *testing.T) {
	withHooks(t)
	startProcess = func(string, string) error { t.Fatal("Status must not start"); return nil }
	checkPort = func(context.Context, string) (bool, error) { return true, nil }
	processRunning = func() (bool, error) { return true, nil }
	portUp, running, err := Status(context.Background(), "localhost:19222")
	if err != nil {
		t.Fatal(err)
	}
	if !portUp || !running {
		t.Fatalf("portUp=%v running=%v", portUp, running)
	}
}

func TestChildEnvOnly(t *testing.T) {
	parentBefore := os.Getenv(debugEnvKey)
	base := []string{"PATH=C:\\Windows", debugEnvKey + "=--foo", "OTHER=1"}
	got := childEnv(base, "19222")
	joined := strings.Join(got, "\n")
	if strings.Contains(joined, "--foo") {
		t.Fatal("old debug argument kept")
	}
	if !strings.Contains(joined, debugEnvKey+"=--remote-debugging-port=19222") {
		t.Fatalf("child env = %v", got)
	}
	if os.Getenv(debugEnvKey) != parentBefore {
		t.Fatal("parent environment changed")
	}
}

func TestStremioCmdFlagsAndEnv(t *testing.T) {
	parentBefore := os.Getenv(debugEnvKey)
	cmd := stremioCmd(`C:\Stremio\stremio-shell-ng.exe`, "19222")
	if cmd.SysProcAttr == nil {
		t.Fatal("missing SysProcAttr")
	}
	if cmd.SysProcAttr.HideWindow {
		t.Fatal("HideWindow would start Stremio invisible")
	}
	want := uint32(detachedProcess | createNewProcessGroup)
	if cmd.SysProcAttr.CreationFlags != want {
		t.Fatalf("CreationFlags = %#x, want %#x", cmd.SysProcAttr.CreationFlags, want)
	}
	found := false
	for _, e := range cmd.Env {
		if strings.HasPrefix(strings.ToUpper(e), debugEnvKey+"=") {
			found = true
			if e != debugEnvKey+"=--remote-debugging-port=19222" {
				t.Fatalf("env %q", e)
			}
		}
	}
	if !found {
		t.Fatal("debug variable missing from child env")
	}
	if os.Getenv(debugEnvKey) != parentBefore {
		t.Fatal("parent environment changed")
	}
}
