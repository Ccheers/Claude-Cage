package workbench

import (
	"context"
	_ "embed"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"al.essio.dev/pkg/shellescape"
)

type joeyProjectMountStatus string

const (
	joeyMountHealthy joeyProjectMountStatus = "healthy"
	joeyMountMissing joeyProjectMountStatus = "missing"
	joeyMountStale   joeyProjectMountStatus = "stale"
	joeyMountBlocked joeyProjectMountStatus = "blocked"
)

//go:embed joey_project_mount_probe.py
var joeyProjectMountProbe []byte

func (s *Server) joeyProbeProjectMount(ctx context.Context, path string) (joeyProjectMountStatus, error) {
	return joeyProbeMount(ctx, s.link(), path)
}

func joeyProbeMount(ctx context.Context, guest Guest, path string) (joeyProjectMountStatus, error) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	cmd := "exec timeout --foreground --kill-after=1s 5s /usr/bin/python3 -I - " + shellescape.Quote(guestPath(path)) + " " + shellescape.Quote(":"+filepath.ToSlash(path))
	out, _, err := guest.QuickInput(ctx, cmd, joeyProjectMountProbe, 128)
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if err != nil {
		return "", fmt.Errorf("无法确认客机项目挂载状态：%w", err)
	}
	switch status := joeyProjectMountStatus(strings.TrimSuffix(string(out), "\n")); status {
	case joeyMountHealthy, joeyMountMissing, joeyMountStale, joeyMountBlocked:
		return status, nil
	default:
		return "", fmt.Errorf("无法识别客机项目挂载探测结果：%q", out)
	}
}
