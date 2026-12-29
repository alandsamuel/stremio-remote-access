package tray

import (
	"context"
	"testing"
	"time"
	"unsafe"
)

func TestStructSizes(t *testing.T) {
	if got := unsafe.Sizeof(notifyIconData{}); got != 976 {
		t.Errorf("NOTIFYICONDATAW = %d bytes, want 976", got)
	}
	if got := unsafe.Sizeof(windowClass{}); got != 80 {
		t.Errorf("WNDCLASSEXW = %d bytes, want 80", got)
	}
	if got := unsafe.Sizeof(message{}); got != 48 {
		t.Errorf("MSG = %d bytes, want 48", got)
	}
}

func TestRunEndsWithContext(t *testing.T) {
	// Twice, because a restart of the icon must not trip over what the first run left behind.
	for range 2 {
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() { done <- Run(ctx, "test", []Item{{Label: "Quit", Action: cancel}}) }()
		time.Sleep(100 * time.Millisecond)
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("Run did not end")
		}
	}
}
