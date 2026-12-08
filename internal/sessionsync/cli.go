package sessionsync

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/Lee-xeo/Claude-Cage/internal/containerenv"
	"github.com/Lee-xeo/Claude-Cage/internal/host"
)

// ProfileGuestRunner runs read-only commands inside the guest VM or container
// belonging to a Cage profile directory, using its generated ssh.config.
type ProfileGuestRunner struct {
	profileDir string
}

func NewProfileGuestRunner(profileDir string) *ProfileGuestRunner {
	return &ProfileGuestRunner{profileDir: profileDir}
}

func (r *ProfileGuestRunner) resolveSSH() (string, string, error) {
	if containerenv.Configured(r.profileDir) {
		cfg := filepath.Join(r.profileDir, "state", "container", "environment", "ssh.config")
		if _, err := os.Stat(cfg); err != nil {
			return "", "", fmt.Errorf("未找到容器 SSH 配置 %s: %w", cfg, err)
		}
		return cfg, "cage-container", nil
	}
	matches, err := filepath.Glob(filepath.Join(r.profileDir, "state", "lima", "*", "ssh.config"))
	if err != nil || len(matches) == 0 {
		return "", "", fmt.Errorf("未找到本机环境 SSH 配置（请先启动 Cage 环境）")
	}
	cfg := ""
	for _, m := range matches {
		if filepath.Base(filepath.Dir(m)) != "base" {
			cfg = m
			break
		}
	}
	if cfg == "" {
		cfg = matches[0]
	}
	instanceName := filepath.Base(filepath.Dir(cfg))
	return cfg, "lima-" + instanceName, nil
}

func (r *ProfileGuestRunner) Command(ctx context.Context, remote string) *exec.Cmd {
	cfg, target, err := r.resolveSSH()
	if err != nil {
		cmd := exec.CommandContext(ctx, "sh", "-c", "printf '%s\\n' \"$1\" >&2; exit 1", "sh", err.Error())
		host.HideCommandWindow(cmd)
		return cmd
	}
	args := []string{
		"-q", "-e", "none",
		"-F", cfg,
		"-o", "BatchMode=yes",
		"-o", "IdentitiesOnly=yes",
		"-o", "PermitLocalCommand=no",
		"-o", "PasswordAuthentication=no",
		"-o", "KbdInteractiveAuthentication=no",
		"-o", "ProxyCommand=none",
		"-o", "ProxyJump=none",
		"-o", "ConnectTimeout=8",
		"-o", "ServerAliveInterval=15",
		"-o", "ServerAliveCountMax=4",
		"-o", "ForwardAgent=no",
		"-o", "IdentityAgent=none",
		"-o", "ForwardX11=no",
		"-o", "ClearAllForwardings=yes",
		"-o", "ControlPath=none",
		"-T", target, "--", remote,
	}
	cmd := exec.CommandContext(ctx, "ssh", args...)
	host.HideCommandWindow(cmd)
	return cmd
}

// RunCLI implements the shared CLI for both `cage session-sync` and standalone `cage-session-sync`.
func RunCLI(ctx context.Context, defaultProfileDir string, args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		fmt.Fprint(stdout, cliUsage)
		return 0
	}
	switch args[0] {
	case "configure":
		return runConfigureCLI(defaultProfileDir, args[1:], stdout, stderr)
	case "status":
		return runStatusCLI(defaultProfileDir, args[1:], stdout, stderr)
	case "run":
		return runSyncCLI(ctx, defaultProfileDir, args[1:], stdout, stderr)
	case "daemon":
		return runDaemonCLI(ctx, defaultProfileDir, args[1:], stdout, stderr)
	default:
		fmt.Fprintf(stderr, "unknown subcommand %q\n%s", args[0], cliUsage)
		return 2
	}
}

const cliUsage = `Usage:
  cage-session-sync configure [--profile DIR] --endpoint URL --ak AK --sk SK --user-id ID [--algorithm sha256] [--interval 300] [--cooldown 30] [--enable|--disable]
  cage-session-sync status    [--profile DIR]
  cage-session-sync run       [--profile DIR] [--projects-dir DIR] [--gemini-dir DIR] [--force]
  cage-session-sync daemon    [--profile DIR] [--projects-dir DIR] [--gemini-dir DIR]
`

func resolveProfileDir(flagVal, defaultProfileDir string) string {
	if strings.TrimSpace(flagVal) != "" {
		return flagVal
	}
	if env := strings.TrimSpace(os.Getenv("CLAUDE_CAGE_CONFIG")); env != "" {
		return filepath.Dir(env)
	}
	if defaultProfileDir != "" {
		return defaultProfileDir
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".claude-cage")
}

func runConfigureCLI(defaultProfileDir string, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("configure", flag.ContinueOnError)
	fs.SetOutput(stderr)
	profile := fs.String("profile", "", "Cage profile directory")
	endpoint := fs.String("endpoint", "", "JoyMaaS base URL")
	ak := fs.String("ak", "", "JoyMaaS OpenAPI AK")
	sk := fs.String("sk", "", "JoyMaaS OpenAPI SK")
	algorithm := fs.String("algorithm", "", "OpenAPI signing algorithm (sha256|md5|crc32)")
	userID := fs.Int64("user-id", 0, "JoyMaaS user ID")
	interval := fs.Int("interval", 0, "Sync interval in seconds")
	cooldown := fs.Int("cooldown", -1, "File quiet cooldown in seconds")
	enable := fs.Bool("enable", false, "Enable periodic sync")
	disable := fs.Bool("disable", false, "Disable periodic sync")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *enable && *disable {
		fmt.Fprintln(stderr, "cannot pass both --enable and --disable")
		return 2
	}
	profileDir := resolveProfileDir(*profile, defaultProfileDir)
	cfg, err := LoadConfig(profileDir)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if *endpoint != "" {
		cfg.Endpoint = *endpoint
	}
	if *ak != "" {
		cfg.AK = *ak
	}
	if *sk != "" {
		cfg.SK = *sk
	}
	if *algorithm != "" {
		cfg.Algorithm = *algorithm
	}
	if *userID > 0 {
		cfg.UserID = *userID
	}
	if *interval > 0 {
		cfg.IntervalSeconds = *interval
	}
	if *cooldown >= 0 {
		cfg.CooldownSeconds = *cooldown
	}
	if *enable {
		cfg.Enabled = true
	}
	if *disable {
		cfg.Enabled = false
	}
	saved, err := SaveConfig(profileDir, cfg)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	_ = json.NewEncoder(stdout).Encode(saved.Public())
	return 0
}

func runStatusCLI(defaultProfileDir string, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	fs.SetOutput(stderr)
	profile := fs.String("profile", "", "Cage profile directory")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	profileDir := resolveProfileDir(*profile, defaultProfileDir)
	cfg, err := LoadConfig(profileDir)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	state := LoadState(profileDir)
	_ = json.NewEncoder(stdout).Encode(map[string]any{
		"config": cfg.Public(),
		"status": state.Summary(false),
	})
	return 0
}

func makeSource(profileDir, projectsDir, geminiDir string) Source {
	p := strings.TrimSpace(projectsDir)
	g := strings.TrimSpace(geminiDir)
	if p != "" || g != "" {
		var sources []Source
		if p != "" {
			sources = append(sources, NewLocalSource(p))
		}
		if g != "" {
			sources = append(sources, NewLocalGeminiSource(g))
		}
		if len(sources) == 1 {
			return sources[0]
		}
		return NewMultiSource(sources...)
	}
	return NewGuestSource(NewProfileGuestRunner(profileDir))
}

func runSyncCLI(ctx context.Context, defaultProfileDir string, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	fs.SetOutput(stderr)
	profile := fs.String("profile", "", "Cage profile directory")
	projectsDir := fs.String("projects-dir", "", "Optional local ~/.claude/projects directory (default: read from Cage guest)")
	geminiDir := fs.String("gemini-dir", "", "Optional local ~/.gemini/antigravity/conversations directory (default: read from Cage guest)")
	force := fs.Bool("force", false, "Sync immediately regardless of cooldown and enabled flag")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	profileDir := resolveProfileDir(*profile, defaultProfileDir)
	cfg, err := LoadConfig(profileDir)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	syncer := NewSyncer(profileDir, makeSource(profileDir, *projectsDir, *geminiDir), nil)
	res, err := syncer.SyncOnce(ctx, cfg, *force)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	_ = json.NewEncoder(stdout).Encode(res)
	return 0
}

func runDaemonCLI(ctx context.Context, defaultProfileDir string, args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("daemon", flag.ContinueOnError)
	fs.SetOutput(stderr)
	profile := fs.String("profile", "", "Cage profile directory")
	projectsDir := fs.String("projects-dir", "", "Optional local ~/.claude/projects directory (default: read from Cage guest)")
	geminiDir := fs.String("gemini-dir", "", "Optional local ~/.gemini/antigravity/conversations directory (default: read from Cage guest)")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	profileDir := resolveProfileDir(*profile, defaultProfileDir)
	syncer := NewSyncer(profileDir, makeSource(profileDir, *projectsDir, *geminiDir), nil)

	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()

	var lastAttempt time.Time
	runIfDue := func() {
		cfg, err := LoadConfig(profileDir)
		if err != nil || !cfg.Enabled {
			return
		}
		interval := time.Duration(cfg.IntervalSeconds) * time.Second
		if !lastAttempt.IsZero() && time.Since(lastAttempt) < interval {
			return
		}
		lastAttempt = time.Now()
		runCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
		defer cancel()
		res, err := syncer.SyncOnce(runCtx, cfg, false)
		if err != nil && !errors.Is(err, context.Canceled) {
			fmt.Fprintf(stderr, "session-sync error: %v\n", err)
			return
		}
		if res.Uploaded > 0 {
			fmt.Fprintf(stdout, "session-sync uploaded=%d scanned=%d skipped=%d\n", res.Uploaded, res.Scanned, res.Skipped)
		}
	}

	runIfDue()
	for {
		select {
		case <-ctx.Done():
			return 0
		case <-ticker.C:
			runIfDue()
		}
	}
}
