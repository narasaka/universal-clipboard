//go:build !darwin

package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/urfave/cli/v3"
	"golang.org/x/term"

	"github.com/narasaka/universal-clipboard/internal/android"
	"github.com/narasaka/universal-clipboard/internal/config"
	"github.com/narasaka/universal-clipboard/internal/iphone"
)

func phoneSetupFlags() []cli.Flag {
	return []cli.Flag{
		&cli.BoolFlag{Name: "iphone", Usage: "also set up iPhone sync (requires an unlocked iPhone via USB)"},
		&cli.BoolFlag{Name: "android", Usage: "also set up Android sync (connect by USB with USB debugging enabled)"},
		&cli.BoolFlag{Name: "wifi", Usage: "allow Wi-Fi as well as USB with --iphone or --android"},
		&cli.BoolFlag{Name: "reuse", Usage: "update --iphone or --android using the saved pairing without connecting a phone"},
	}
}

func phoneSetupComplete(cfg *config.Config, useIPhone, useAndroid, wifi, reuse bool, logs string) error {
	if useIPhone && !cfg.IPhoneEnabled {
		setupComplete("iPhone sync is still paused.", "Resume  uclip start --iphone")
		return nil
	}
	if useAndroid && !cfg.AndroidEnabled {
		setupComplete("Android sync is still paused.", "Resume  uclip start --android")
		return nil
	}
	message := "Keep your phone connected by USB to sync."
	if useAndroid && reuse {
		p, err := loadAndroidPairing()
		if err != nil {
			return err
		}
		wifi = p.Address != ""
	}
	if wifi {
		message = "Keep both devices on the same network for Wi-Fi sync."
		if !reuse {
			message = "You can unplug your phone now. Keep both devices on the same network."
		}
	}
	setupComplete(message, "Status  "+statusCommand(cfg.Port), logs)
	return nil
}

func pairingPath() string {
	return filepath.Join(filepath.Dir(config.DefaultPath()), "iphone.udid")
}

func savedPhone() (string, error) {
	data, err := os.ReadFile(pairingPath())
	id := strings.TrimSpace(string(data))
	if err != nil || !filepath.IsLocal(id) || strings.ContainsAny(id, `/\`) || id == "." {
		return "", errors.New("no saved pairing: connect an unlocked iPhone via USB and omit --reuse")
	}
	return id, nil
}

// setupIPhone pairs the iPhone unless reusing a saved pairing. The daemon
// runs iPhone sync from then on, with the Wi-Fi choice saved here.
func setupIPhone(ctx context.Context, wifi, reuse bool) error {
	if !reuse {
		fmt.Println("Only pair with a computer you trust.")
		id, err := iphone.Pair(ctx, "", wifi)
		if errors.Is(err, iphone.ErrDeveloperMode) && term.IsTerminal(int(os.Stdin.Fd())) {
			fmt.Fprintln(os.Stderr, err)
			fmt.Fprint(os.Stderr, "Press Enter when the same iPhone is unlocked and reconnected by USB. ")
			if _, readErr := bufio.NewReader(os.Stdin).ReadString('\n'); readErr == nil {
				id, err = iphone.Pair(ctx, id, wifi)
			}
		}
		if err != nil {
			return err
		}
		if err := installFile(pairingPath(), []byte(id+"\n")); err != nil {
			return err
		}
		fmt.Println("Paired iPhone.")
	}
	settings, err := json.Marshal(iphoneSettings{WiFi: wifi})
	if err != nil {
		return err
	}
	return installFile(iphoneSettingsPath(), append(settings, '\n'))
}

var disableIPhoneWifi = iphone.DisableWifi

func addPhoneCommands(cmd *cli.Command) {
	up := cmd.Command("up")
	up.Flags = append(up.Flags, &cli.BoolFlag{Name: "external-iphone", Usage: "leave the iPhone bridge to a separate uclip iphone process"})
	cmd.Commands = append(cmd.Commands, &cli.Command{
		Name: "iphone", Usage: "Run the paired iPhone bridge in the foreground (use with uclip up --external-iphone)",
		Flags:  []cli.Flag{&cli.BoolFlag{Name: "wifi", Usage: "also discover the paired phone over Wi-Fi"}, &cli.BoolFlag{Name: "images", Usage: "enable image syncing (experimental)"}},
		Action: runIPhone,
		Commands: []*cli.Command{{
			Name: "disable-wifi", Usage: "Turn off wireless access on the paired iPhone via USB",
			Action: func(ctx context.Context, c *cli.Command) error {
				if c.NArg() != 0 {
					return errors.New("usage: uclip iphone disable-wifi")
				}
				if _, err := useServiceEnv(); err != nil {
					return err
				}
				id, err := savedPhone()
				if err != nil {
					return err
				}
				return disableIPhoneWifi(ctx, id)
			},
		}},
	})
}

func runIPhone(ctx context.Context, c *cli.Command) error {
	if c.NArg() != 0 {
		return errors.New("usage: uclip iphone [--wifi]")
	}
	id, err := savedPhone()
	if err != nil {
		return err
	}
	cfg, err := config.Load(config.DefaultPath())
	if err != nil {
		return err
	}
	if !cfg.IPhoneEnabled {
		return errors.New("iPhone sync is paused. Run uclip start --iphone to resume")
	}
	return iphone.Run(ctx, id, c.Bool("wifi"), cfg.Port, cfg.MaxPayloadBytes(), cfg.SyncImages || c.Bool("images"))
}

// Update only the selected setting. Preserve other fields, including ones
// that this version of the CLI doesn't recognize.
func setPhoneSync(action string, useIPhone, useAndroid bool) error {
	unlock, err := lockService()
	if err != nil {
		return err
	}
	defer unlock()
	serviceStatus, err := useServiceEnv()
	if err != nil {
		return err
	}
	if useIPhone {
		if hasLegacyIPhoneUnit() {
			return errors.New("run uclip setup --iphone --reuse (add --wifi if you use it) to migrate the separate iPhone service first")
		}
		if _, err := savedPhone(); err != nil {
			return errors.New("no paired iPhone. Run uclip setup --iphone")
		}
		if _, err := loadIPhoneSettings(); err != nil {
			return errors.New("missing or invalid iPhone settings. Run uclip setup --iphone --reuse (add --wifi if needed)")
		}
	}
	if useAndroid {
		if _, err := loadAndroidPairing(); err != nil {
			return errors.New("no paired Android phone. Run uclip setup --android")
		}
	}
	serviceErr := serviceStatus()
	if serviceErr != nil && !errors.Is(serviceErr, errNoService) {
		return serviceErr
	}
	path := config.DefaultPath()
	cfg, err := config.Load(path)
	if err != nil {
		return err
	}
	if err := checkForeground(context.Background(), cfg.Port); err != nil {
		return err
	}
	path, err = filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil || fields == nil {
		return errors.New("expected a JSON object in config.json")
	}
	enable := action == "start"
	value := json.RawMessage(strconv.FormatBool(enable))
	var names, flags []string
	if useIPhone {
		fields["iphone_enabled"] = value
		names, flags = append(names, "iPhone"), append(flags, "--iphone")
	}
	if useAndroid {
		fields["android_enabled"] = value
		names, flags = append(names, "Android"), append(flags, "--android")
	}
	what := strings.Join(names, " and ") + " sync"
	data, err = json.MarshalIndent(fields, "", "  ")
	if err != nil {
		return err
	}
	if err := installFile(path, append(data, '\n')); err != nil {
		return err
	}
	if serviceErr != nil {
		fmt.Println("Saved " + what + " setting. Run uclip setup to start background sync.")
		return nil
	}
	if err := restartService(enable); err != nil {
		return fmt.Errorf("saved phone settings, but could not apply them: %w", err)
	}
	if enable {
		fmt.Println(successTitle(what + " enabled."))
	} else {
		fmt.Println(successTitle(what + " paused."))
		fmt.Println("  It stays paused after login. Resume with uclip start " + strings.Join(flags, " ") + ".")
	}
	return nil
}

// setupAndroid pairs the phone unless reusing a saved pairing. The daemon
// runs Android sync from then on.
func setupAndroid(ctx context.Context, wifi, reuse bool) error {
	if reuse {
		p, err := loadAndroidPairing()
		if err != nil {
			return errors.New("no saved pairing: connect the phone via USB and omit --reuse")
		}
		if wifi && p.Address == "" {
			return errors.New("connect the phone by USB and omit --reuse to enable Android Wi-Fi")
		}
		return nil
	}
	fmt.Println("Only allow USB debugging for a computer you trust.")
	pairing, err := android.Pair(ctx, wifi)
	if err != nil {
		return err
	}
	return saveAndroidPairing(pairing)
}
