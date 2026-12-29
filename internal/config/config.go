// Package config loads and stores ports, the Stremio path, and paired devices.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const (
	defaultPhonePort     = 8090
	defaultDashboardPort = 8091
	configDirName        = "stremio-remote"
	configFileName       = "config.json"
	fileMode             = 0o600
	dirMode              = 0o700
)

// Settings are the values other packages read at startup.
type Settings struct {
	PhonePort     int
	DashboardPort int
	StremioPath   string
}

// Record is one paired phone. TokenHash is the hex SHA-256 of the device token.
type Record struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	TokenHash string    `json:"tokenHash"`
	PairedAt  time.Time `json:"pairedAt"`
	LastSeen  time.Time `json:"lastSeen"`
	IP        string    `json:"ip,omitempty"`
	MAC       string    `json:"mac,omitempty"`
}

type fileData struct {
	PhonePort     int      `json:"phonePort"`
	DashboardPort int      `json:"dashboardPort"`
	StremioPath   string   `json:"stremioPath"`
	Devices       []Record `json:"devices"`
}

// Store holds the config file in memory and writes it atomically.
type Store struct {
	mu       sync.Mutex
	path     string
	settings Settings
	devices  []Record
}

// DefaultPath is %AppData%\stremio-remote\config.json on Windows.
func DefaultPath() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("config dir: %w", err)
	}
	return filepath.Join(dir, configDirName, configFileName), nil
}

// Load reads path. A missing file is created with defaults. A corrupt file is an error
// and is left unchanged.
func Load(path string) (*Store, error) {
	if path == "" {
		return nil, errors.New("config path is empty")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if !os.IsNotExist(err) {
			return nil, fmt.Errorf("read config: %w", err)
		}
		s := &Store{path: path, settings: defaultSettings(), devices: []Record{}}
		if err := s.writeLocked(); err != nil {
			return nil, err
		}
		return s, nil
	}
	var raw fileData
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("corrupt config: %w", err)
	}
	settings, err := settingsFromFile(raw)
	if err != nil {
		return nil, err
	}
	devices := raw.Devices
	if devices == nil {
		devices = []Record{}
	}
	return &Store{path: path, settings: settings, devices: cloneRecords(devices)}, nil
}

// Settings returns the ports and Stremio path.
func (s *Store) Settings() Settings {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.settings
}

// Devices returns a copy of the stored device records.
func (s *Store) Devices() []Record {
	s.mu.Lock()
	defer s.mu.Unlock()
	return cloneRecords(s.devices)
}

// ReplaceDevices writes records to disk and then replaces the in-memory list.
func (s *Store) ReplaceDevices(records []Record) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	prev := s.devices
	s.devices = cloneRecords(records)
	if err := s.writeLocked(); err != nil {
		s.devices = prev
		return err
	}
	return nil
}

func (s *Store) writeLocked() error {
	payload, err := json.MarshalIndent(fileData{
		PhonePort:     s.settings.PhonePort,
		DashboardPort: s.settings.DashboardPort,
		StremioPath:   s.settings.StremioPath,
		Devices:       s.devices,
	}, "", "  ")
	if err != nil {
		return fmt.Errorf("encode config: %w", err)
	}
	payload = append(payload, '\n')
	return writeAtomic(s.path, payload)
}

func defaultSettings() Settings {
	return Settings{
		PhonePort:     defaultPhonePort,
		DashboardPort: defaultDashboardPort,
		StremioPath:   defaultStremioPath(),
	}
}

func defaultStremioPath() string {
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		base, _ = os.UserCacheDir()
	}
	if base == "" {
		return "stremio-shell-ng.exe"
	}
	return filepath.Join(base, "Programs", "Stremio", "stremio-shell-ng.exe")
}

func settingsFromFile(raw fileData) (Settings, error) {
	s := defaultSettings()
	if raw.PhonePort != 0 {
		if !validPort(raw.PhonePort) {
			return Settings{}, fmt.Errorf("corrupt config: phonePort %d", raw.PhonePort)
		}
		s.PhonePort = raw.PhonePort
	}
	if raw.DashboardPort != 0 {
		if !validPort(raw.DashboardPort) {
			return Settings{}, fmt.Errorf("corrupt config: dashboardPort %d", raw.DashboardPort)
		}
		s.DashboardPort = raw.DashboardPort
	}
	if s.PhonePort == s.DashboardPort {
		return Settings{}, fmt.Errorf("invalid config: phonePort and dashboardPort are both %d", s.PhonePort)
	}
	if raw.StremioPath != "" {
		s.StremioPath = raw.StremioPath
	}
	return s, nil
}

func validPort(p int) bool {
	return p > 0 && p <= 65535
}

func cloneRecords(in []Record) []Record {
	if len(in) == 0 {
		return []Record{}
	}
	out := make([]Record, len(in))
	copy(out, in)
	return out
}

func writeAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, dirMode); err != nil {
		return fmt.Errorf("create config dir: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".config-*.tmp")
	if err != nil {
		return fmt.Errorf("temp config: %w", err)
	}
	tmpName := tmp.Name()
	ok := false
	defer func() {
		if !ok {
			_ = os.Remove(tmpName)
		}
	}()
	if err := tmp.Chmod(fileMode); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("chmod temp config: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write temp config: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync temp config: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close temp config: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("replace config: %w", err)
	}
	ok = true
	return nil
}
