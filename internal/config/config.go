package config

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"

	"github.com/narasaka/universal-clipboard/internal/protocol"
)

const DefaultPort = 8377

// Config stores persistent settings for a uclip node.
type Config struct {
	DeviceID         string   `json:"device_id"`
	DeviceName       string   `json:"device_name"`
	Port             int      `json:"port"`
	Mode             string   `json:"mode"` // "tailscale" (default), "relay", or "hybrid"
	RelayURL         string   `json:"relay_url,omitempty"`
	Room             string   `json:"room,omitempty"`
	Secret           string   `json:"secret,omitempty"`
	StaticPeers      []string `json:"static_peers,omitempty"` // optional host:port list
	ExcludePeers     []string `json:"exclude_peers,omitempty"`
	MaxPayloadMB     int      `json:"max_payload_mb"`
	SyncFiles        bool     `json:"sync_files"`
	SyncImages       bool     `json:"sync_images"`
	SyncRemoteApple  bool     `json:"sync_remote_apple"` // macOS: resolve com.apple.is-remote-clipboard (iOS Universal Clipboard)
	PollIntervalMs   int      `json:"poll_interval_ms"`  // macOS/X11 poll cadence
	PullOnStart      bool     `json:"pull_on_start"`
	IPhoneEnabled    bool     `json:"iphone_enabled"`  // local iPhone helper API
	AndroidEnabled   bool     `json:"android_enabled"` // Android sync over adb in the daemon
	IPhoneWhileAwake bool     `json:"iphone_while_awake,omitempty"`
}

// DefaultPath returns ~/.config/uclip/config.json.
func DefaultPath() string {
	if xdg := os.Getenv("XDG_CONFIG_HOME"); xdg != "" {
		return filepath.Join(xdg, "uclip", "config.json")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".config", "uclip", "config.json")
}

// CacheDir returns the cache directory for received media files.
func CacheDir() string {
	if runtime.GOOS == "darwin" {
		home, _ := os.UserHomeDir()
		return filepath.Join(home, "Library", "Caches", "uclip", "received")
	}
	if runtime.GOOS == "windows" {
		if local, err := os.UserCacheDir(); err == nil && filepath.IsAbs(local) {
			return filepath.Join(local, "uclip", "received")
		}
	}
	if xdg := os.Getenv("XDG_CACHE_HOME"); xdg != "" && (runtime.GOOS != "windows" || filepath.IsAbs(xdg)) {
		return filepath.Join(xdg, "uclip", "received")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".cache", "uclip", "received")
}

// Default returns a ready-to-run zero-config Tailscale configuration.
func Default() *Config {
	host, _ := os.Hostname()
	if host == "" {
		host = runtime.GOOS + "-device"
	}
	var idBuf [8]byte
	_, _ = rand.Read(idBuf[:])
	return &Config{
		DeviceID:        hex.EncodeToString(idBuf[:]),
		DeviceName:      host,
		Port:            DefaultPort,
		Mode:            "tailscale",
		Room:            "default",
		MaxPayloadMB:    5,
		SyncFiles:       false,
		SyncImages:      false,
		SyncRemoteApple: true,
		PollIntervalMs:  250,
		PullOnStart:     false,
		IPhoneEnabled:   true,
		AndroidEnabled:  true,
	}
}

// Load reads config from path, creating defaults if missing.
func Load(path string) (*Config, error) {
	if path == "" {
		path = DefaultPath()
	}
	b, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			cfg := Default()
			if err := Save(path, cfg); err != nil {
				return nil, err
			}
			return cfg, nil
		}
		return nil, err
	}
	cfg := Default()
	// Honor the old opt-out on upgrades unless iphone_enabled is set.
	var disk struct {
		*Config
		ShortcutsEnabled *bool `json:"shortcuts_enabled"`
		IPhoneEnabled    *bool `json:"iphone_enabled"`
	}
	disk.Config = cfg
	if err := json.Unmarshal(b, &disk); err != nil {
		return nil, err
	}
	if disk.IPhoneEnabled != nil {
		cfg.IPhoneEnabled = *disk.IPhoneEnabled
	} else if disk.ShortcutsEnabled != nil {
		cfg.IPhoneEnabled = *disk.ShortcutsEnabled
	}
	if cfg.Port <= 0 {
		cfg.Port = DefaultPort
	}
	if cfg.Mode == "" {
		cfg.Mode = "tailscale"
	}
	if cfg.MaxPayloadMB <= 0 {
		cfg.MaxPayloadMB = 50
	}
	if cfg.PollIntervalMs <= 0 {
		cfg.PollIntervalMs = 250
	}
	if cfg.DeviceID == "" {
		cfg.DeviceID = Default().DeviceID
	}
	if cfg.DeviceName == "" {
		cfg.DeviceName = Default().DeviceName
	}
	return cfg, nil
}

// Save writes config atomically with 0600 permissions (protects secret).
func Save(path string, cfg *Config) error {
	if path == "" {
		path = DefaultPath()
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// MaxPayloadBytes returns the configured byte limit.
func (c *Config) MaxPayloadBytes() int {
	if c.MaxPayloadMB <= 0 {
		return protocol.DefaultMaxPayloadBytes
	}
	return c.MaxPayloadMB << 20
}
