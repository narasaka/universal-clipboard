//go:build !darwin

package main

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"github.com/narasaka/universal-clipboard/internal/config"
	"github.com/narasaka/universal-clipboard/internal/iphone"
)

// iphoneSettings is saved by setup next to the pairing in iphone.udid.
type iphoneSettings struct {
	WiFi bool `json:"wifi"`
}

func iphoneSettingsPath() string {
	return filepath.Join(filepath.Dir(config.DefaultPath()), "iphone.json")
}

var (
	runIPhoneBridge = iphone.Run
	runIPhoneAwake  = iphone.RunWhileAwake
)

// The old unit may be disabled or temporarily stopped. Its presence still
// means setup hasn't handed responsibility to the daemon.
func legacyIPhoneUnit() string {
	return filepath.Join(filepath.Dir(filepath.Dir(config.DefaultPath())), "systemd", "user", "uclip-iphone.service")
}

func hasLegacyIPhoneUnit() bool {
	if runtime.GOOS != "linux" {
		return false
	}
	_, err := os.Lstat(legacyIPhoneUnit())
	return !errors.Is(err, os.ErrNotExist)
}

func loadIPhoneSettings() (iphoneSettings, error) {
	var settings iphoneSettings
	data, err := os.ReadFile(iphoneSettingsPath())
	if err != nil {
		return settings, err
	}
	if err := json.Unmarshal(data, &settings); err != nil {
		return settings, err
	}
	return settings, nil
}

// startIPhone runs iPhone sync inside the daemon when an iPhone is paired,
// retrying whenever the bridge stops, as the separate service used to.
func startIPhone(ctx context.Context, cfg *config.Config, logger *log.Logger, wg *sync.WaitGroup) {
	if !cfg.IPhoneEnabled {
		return
	}
	id, err := savedPhone()
	if err != nil {
		return
	}
	if hasLegacyIPhoneUnit() {
		logger.Println("iphone: separate uclip-iphone service found. Run uclip setup --iphone --reuse (add --wifi if you use it) to migrate")
		return
	}
	// A saved UDID alone may belong to a disabled pre-migration install.
	settings, err := loadIPhoneSettings()
	if err != nil {
		logger.Printf("iphone: cannot read %s. Run uclip setup --iphone --reuse (add --wifi if needed)", iphoneSettingsPath())
		return
	}
	run := runIPhoneBridge
	if cfg.IPhoneWhileAwake {
		run = runIPhoneAwake
	}
	startBridge(ctx, wg, logger, "iphone", func() error {
		return run(ctx, id, settings.WiFi, cfg.Port, cfg.MaxPayloadBytes())
	})
}

// Match the separate service's restart delay, without delaying shutdown.
var bridgeRestartDelay = 3 * time.Second

func startBridge(ctx context.Context, wg *sync.WaitGroup, logger *log.Logger, name string, run func() error) {
	wg.Go(func() {
		for ctx.Err() == nil {
			err := run()
			if ctx.Err() != nil {
				return
			}
			if err != nil {
				logger.Printf("%s: sync interrupted: %v", name, err)
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(bridgeRestartDelay):
			}
		}
	})
}
