package config

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestDefaultPath(t *testing.T) {
	path, err := DefaultPath()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(path, filepath.Join(configDirName, configFileName)) {
		t.Fatalf("path %q", path)
	}
}

func TestLoadCreatesDefaults(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", configFileName)
	store, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	got := store.Settings()
	if got.PhonePort != 8090 || got.DashboardPort != 8091 {
		t.Fatalf("ports %+v", got)
	}
	if !strings.HasSuffix(got.StremioPath, filepath.Join("Programs", "Stremio", "stremio-shell-ng.exe")) {
		t.Fatalf("stremio path %q", got.StremioPath)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
}

func TestCorruptFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), configFileName)
	corrupt := []byte("{not json")
	if err := os.WriteFile(path, corrupt, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil {
		t.Fatal("expected corrupt config error")
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(corrupt) {
		t.Fatalf("corrupt file was replaced: %q", got)
	}
}

func TestReplaceDevicesRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), configFileName)
	store, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 29, 1, 0, 0, 0, time.UTC)
	rec := Record{ID: "abc", Name: "Phone", TokenHash: "deadbeef", PairedAt: now, LastSeen: now}
	if err := store.ReplaceDevices([]Record{rec}); err != nil {
		t.Fatal(err)
	}
	reloaded, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	got := reloaded.Devices()
	if len(got) != 1 || got[0].ID != "abc" || got[0].TokenHash != "deadbeef" {
		t.Fatalf("devices %+v", got)
	}
}

func TestEqualPortsRejected(t *testing.T) {
	for _, body := range []string{
		`{"phonePort": 9000, "dashboardPort": 9000}`,
		`{"phonePort": 8091}`,
	} {
		path := filepath.Join(t.TempDir(), configFileName)
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(path); err == nil {
			t.Fatalf("%s was accepted", body)
		}
	}
}

func TestFailedReplaceKeepsOldState(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, configFileName)
	store, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	// A folder at the destination makes the final rename fail. An empty one would
	// also be lost if the code ever deleted the destination first.
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := store.ReplaceDevices([]Record{{ID: "x"}}); err == nil {
		t.Fatal("expected a replace error")
	}
	if info, err := os.Stat(path); err != nil || !info.IsDir() {
		t.Fatalf("destination was removed: %v", err)
	}
	if got := store.Devices(); len(got) != 0 {
		t.Fatalf("devices changed after a failed save: %+v", got)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("temp file left behind: %v", entries)
	}
}

func TestStoreConcurrentAccess(t *testing.T) {
	path := filepath.Join(t.TempDir(), configFileName)
	store, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			_ = store.Settings()
			_ = store.Devices()
			_ = store.ReplaceDevices([]Record{{ID: "x", Name: "Phone", TokenHash: "aa"}})
		})
	}
	wg.Wait()
}
