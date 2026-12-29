package main

import (
	"context"
	"errors"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestWaitForAddress(t *testing.T) {
	calls := 0
	lookup := func() (string, error) {
		if calls++; calls < 3 {
			return "", errors.New("no network")
		}
		return "192.168.1.20", nil
	}
	host, err := waitForAddress(t.Context(), lookup, time.Millisecond)
	if err != nil || host != "192.168.1.20" || calls != 3 {
		t.Fatalf("got %q, %v after %d calls", host, err, calls)
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	calls = 0
	if _, err := waitForAddress(ctx, lookup, time.Hour); err == nil {
		t.Fatal("stopping the program did not end the wait")
	}
}

func TestLogToAppends(t *testing.T) {
	defer log.SetOutput(os.Stderr)
	path := filepath.Join(t.TempDir(), "new", logFileName)
	for _, line := range []string{"first", "second"} {
		file, err := logTo(path)
		if err != nil {
			t.Fatal(err)
		}
		log.Print(line)
		_ = file.Close()
	}
	data, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(data), "first\n") || !strings.Contains(string(data), "second\n") {
		t.Fatalf("log %q, %v", data, err)
	}
}
