package main

// Cage-Joey seams in the upstream cmd/cage files: run() asks runJoeyCommand
// first (main.go) and runHostUpdate asks joeyUpdateChannelDisabled
// (update.go). Keep each upstream change to that single call.

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/Lee-xeo/Claude-Cage/internal/appupdate"
	"github.com/Lee-xeo/Claude-Cage/internal/sessionsync"
	"github.com/Lee-xeo/Claude-Cage/internal/workbench"
)

// runJoeyCommand handles the fork's subcommands. handled is false for every
// command that belongs to upstream Cage.
func runJoeyCommand(args []string, configPath string) (code int, handled bool) {
	if len(args) == 0 {
		return 0, false
	}
	switch args[0] {
	case "cloud-upgrade-network":
		if len(args) != 1 {
			return fail(fmt.Errorf("cloud-upgrade-network 不接受参数")), true
		}
		if err := workbench.JoeyCaptureCloudUpgradeNetwork(context.Background(), configPath, os.Stdout); err != nil {
			return fail(err), true
		}
		return 0, true
	case "session-sync":
		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer cancel()
		return sessionsync.RunCLI(ctx, filepath.Dir(configPath), args[1:], os.Stdout, os.Stderr), true
	}
	return 0, false
}

// joeyUpdateChannelDisabled prints why `cage update` did nothing while the
// Cage-Joey update channel does not exist yet (see appupdate/joey_channel.go).
func joeyUpdateChannelDisabled(stdout io.Writer, release appupdate.State) bool {
	if release.Phase != "current" || release.Message != appupdate.ChannelDisabledMessage {
		return false
	}
	fmt.Fprintf(stdout, "Cage %s：%s。\n", release.CurrentVersion, release.Message)
	return true
}
