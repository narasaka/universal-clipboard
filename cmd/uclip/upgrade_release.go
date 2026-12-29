package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/narasaka/universal-clipboard/internal/release"
)

const releaseTimeout = 15 * time.Minute

func upgradeRelease(ctx context.Context, bin, current string, check bool) error {
	original, err := os.Stat(bin)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, releaseTimeout)
	defer cancel()
	latest, err := release.Latest(ctx)
	if err != nil {
		return fmt.Errorf("check latest UClip release: %w", err)
	}
	if !upgradeNeeded(latest.Version, current, check) {
		return nil
	}
	dir := filepath.Dir(bin)
	stage, err := os.MkdirTemp(dir, ".uclip-upgrade-*")
	if err != nil {
		return fmt.Errorf("prepare upgrade beside %s: %w", bin, err)
	}
	defer os.RemoveAll(stage)
	if err := latest.Download(ctx, stage); err != nil {
		return err
	}
	app := filepath.Join(dir, release.App)
	hasApp := true
	if _, err := os.Stat(app); errors.Is(err, fs.ErrNotExist) {
		hasApp = false
	}
	stagedCLI, stagedApp := filepath.Join(stage, release.CLI), filepath.Join(stage, release.App)
	if err := reportsVersion(ctx, latest.Version, stagedCLI, "version"); err != nil {
		return err
	}
	if hasApp {
		if err := reportsVersion(ctx, latest.Version, stagedApp, "--version"); err != nil {
			return err
		}
	}
	if now, err := os.Stat(bin); err != nil || !os.SameFile(original, now) {
		return errors.New("UClip changed during upgrade. Run uclip version to check the installed release")
	}
	if hasApp {
		if err := os.Rename(stagedApp, app); err != nil {
			return fmt.Errorf("replace %s: %w", app, err)
		}
	}
	if err := os.Rename(stagedCLI, bin); err != nil {
		return fmt.Errorf("replace %s: %w", bin, err)
	}
	return finishUpgrade(bin, latest.Version)
}

func reportsVersion(ctx context.Context, version, bin, arg string) error {
	out, err := exec.CommandContext(ctx, bin, arg).CombinedOutput()
	if err != nil || !slices.Contains(strings.Fields(string(out)), version) {
		return fmt.Errorf("%s %s does not run on this computer: %s", filepath.Base(bin), version, cmp.Or(strings.TrimSpace(string(out)), fmt.Sprint(err)))
	}
	return nil
}
