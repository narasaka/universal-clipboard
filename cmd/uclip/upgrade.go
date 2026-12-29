package main

import (
	"context"
	"debug/buildinfo"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"

	"github.com/urfave/cli/v3"
	"golang.org/x/mod/semver"

	usync "github.com/narasaka/universal-clipboard/internal/sync"
)

const modulePath = "github.com/narasaka/universal-clipboard"
const commandPath = modulePath + "/cmd/uclip"

func usesExecutable(path, bin string) bool {
	resolved, err := filepath.EvalSymlinks(path)
	return err == nil && resolved == bin
}

func runUpgrade(ctx context.Context, c *cli.Command) error {
	if c.NArg() != 0 {
		return errors.New("usage: uclip upgrade [--check]")
	}
	if c.Bool("automatic") && usync.Release == "" {
		fmt.Println("Skipping the automatic upgrade because this UClip was built from source.")
		return nil
	}
	signal.Ignore(syscall.SIGPIPE)
	bin, err := os.Executable()
	if err != nil {
		return err
	}
	bin, err = filepath.EvalSymlinks(bin)
	if err != nil {
		return err
	}
	if usync.Release != "" {
		return upgradeRelease(ctx, bin, usync.Release, c.Bool("check"))
	}
	return upgrade(ctx, bin, usync.Version, c.Bool("check"))
}

func upgradeNeeded(latest, current string, check bool) bool {
	if semver.Compare(latest, current) <= 0 {
		fmt.Printf("UClip %s is up to date.\n", current)
		return false
	}
	if check {
		fmt.Printf("UClip %s is available (installed %s). Run uclip upgrade to install it.\n", latest, current)
		return false
	}
	fmt.Printf("Upgrading UClip from %s to %s...\n", current, latest)
	return true
}

func finishUpgrade(bin, latest string) error {
	fmt.Printf("Installed UClip %s at %s.\n", latest, bin)
	warnSharedPairing()
	if err := restartUpgradedServices(bin); err != nil {
		return fmt.Errorf("upgrade installed, but restarting UClip failed: %w", err)
	}
	return nil
}

func upgrade(ctx context.Context, bin, current string, check bool) error {
	original, err := os.Stat(bin)
	if err != nil {
		return err
	}
	goBin, err := exec.LookPath("go")
	if err != nil {
		return errors.New("install Go to upgrade UClip")
	}
	// Resolve the release outside the caller's module and workspace. Let Go
	// apply version retractions and use the user's proxy and checksum settings.
	dir, err := os.MkdirTemp("", "uclip-version-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	goCmd := func(args ...string) *exec.Cmd {
		cmd := exec.CommandContext(ctx, goBin, args...)
		cmd.Dir = dir
		cmd.Env = append(cmd.Environ(), "GOWORK=off", "GO111MODULE=on", "GOOS="+runtime.GOOS, "GOARCH="+runtime.GOARCH)
		cmd.Stderr = os.Stderr
		return cmd
	}
	out, err := goCmd("list", "-m", "-f", "{{.Version}}", modulePath+"@latest").Output()
	if err != nil {
		return fmt.Errorf("check latest UClip release: %w", err)
	}
	latest := strings.TrimSpace(string(out))
	if !semver.IsValid(latest) || semver.Prerelease(latest) != "" {
		return fmt.Errorf("no stable UClip release found (Go returned %q)", latest)
	}
	if !upgradeNeeded(latest, current, check) {
		return nil
	}
	// Build on the same filesystem so the final rename is atomic.
	stage, err := os.MkdirTemp(filepath.Dir(bin), ".uclip-upgrade-*")
	if err != nil {
		return fmt.Errorf("prepare upgrade beside %s: %w", bin, err)
	}
	defer os.RemoveAll(stage)
	install := goCmd("install", "-trimpath", "-ldflags=-s -w", commandPath+"@"+latest)
	install.Env = append(install.Env, "GOBIN="+stage)
	if err := install.Run(); err != nil {
		return fmt.Errorf("build UClip %s: %w", latest, err)
	}
	candidate := filepath.Join(stage, "uclip")
	if runtime.GOOS == "windows" {
		candidate += ".exe"
	}
	info, err := buildinfo.ReadFile(candidate)
	if err != nil || info.Path != commandPath || info.Main.Path != modulePath || info.Main.Version != latest {
		return fmt.Errorf("could not verify the UClip %s build", latest)
	}
	if now, err := os.Stat(bin); err != nil || !os.SameFile(original, now) {
		return errors.New("UClip changed during upgrade. Run uclip version to check the installed release")
	}
	replace := os.Rename
	if runtime.GOOS == "windows" {
		replace = replaceRunningExecutable
	}
	if err := replace(candidate, bin); err != nil {
		return fmt.Errorf("replace %s: %w", bin, err)
	}
	return finishUpgrade(bin, latest)
}

const oldCopyPrefix = ".uclip-old-"
const completedUpgradeMarker = ".uclip-upgrade-completed"

func replaceRunningExecutable(candidate, bin string) error {
	removeOldCopies(bin)
	stage, err := os.MkdirTemp(filepath.Dir(bin), oldCopyPrefix+"*")
	if err != nil {
		return err
	}
	old := filepath.Join(stage, filepath.Base(bin))
	if err := os.Rename(bin, old); err != nil {
		os.Remove(stage)
		return err
	}
	if err := os.Rename(candidate, bin); err != nil {
		if os.Rename(old, bin) != nil {
			return fmt.Errorf("%w. The previous UClip is at %s", err, old)
		}
		os.Remove(stage)
		return err
	}
	os.WriteFile(filepath.Join(stage, completedUpgradeMarker), nil, 0644)
	return nil
}

func removeOldCopies(bin string) {
	dir, name := filepath.Split(bin)
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if !e.IsDir() || !strings.HasPrefix(e.Name(), oldCopyPrefix) {
			continue
		}
		stage := filepath.Join(dir, e.Name())
		marker := filepath.Join(stage, completedUpgradeMarker)
		if info, err := os.Lstat(marker); err != nil || !info.Mode().IsRegular() {
			continue
		}
		if err := os.Remove(filepath.Join(stage, name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			continue
		}
		remaining, err := os.ReadDir(stage)
		if err == nil && len(remaining) == 1 && remaining[0].Name() == completedUpgradeMarker && os.Remove(marker) == nil {
			os.Remove(stage)
		}
	}
}
