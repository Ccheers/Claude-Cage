package cage

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestJoeyGuestServicesUpdatesAPTBeforeInstall(t *testing.T) {
	skipGuestScriptOnWindows(t)
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash unavailable")
	}

	extractStep := func(marker string) string {
		t.Helper()
		start := strings.Index(guestServices, marker)
		if start < 0 {
			t.Fatalf("step %q not found in guest-services.sh", marker)
		}
		end := strings.Index(guestServices[start:], "\nfi\n")
		if end < 0 {
			t.Fatalf("closing fi for %q not found in guest-services.sh", marker)
		}
		return guestServices[start : start+end+4]
	}

	baseTools := []string{
		"ip", "iptables", "Xtigervnc", "openbox", "xrandr", "xdotool",
		"ibus-daemon", "python3", "gnome-keyring-daemon", "gdbus", "xdg-mime",
	}

	for _, tc := range []struct {
		name    string
		marker  string
		missing string
		wantPkg string
	}{
		{
			name:    "base services missing keyring daemon",
			marker:  "if ! command -v ip >/dev/null",
			missing: "gnome-keyring-daemon",
			wantPkg: "gnome-keyring",
		},
		{
			name:    "base services missing gdbus",
			marker:  "if ! command -v ip >/dev/null",
			missing: "gdbus",
			wantPkg: "libglib2.0-bin",
		},
		{
			name:    "base services all present skips apt",
			marker:  "if ! command -v ip >/dev/null",
			missing: "",
		},
		{
			name:    "xdg-utils missing updates before install",
			marker:  "if ! command -v xdg-mime >/dev/null",
			missing: "xdg-mime",
			wantPkg: "xdg-utils",
		},
		{
			name:    "xdg-utils present skips apt",
			marker:  "if ! command -v xdg-mime >/dev/null",
			missing: "",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bin := t.TempDir()
			tools := map[string]string{
				"sudo":    `shift; while case "$1" in *=*) true ;; *) false ;; esac; do shift; done; exec "$@"`,
				"apt-get": `printf '%s\n' "$*" >> "$FIXTURE/apt-calls"`,
			}
			for _, name := range baseTools {
				if name != tc.missing {
					tools[name] = "exit 0"
				}
			}
			for name, body := range tools {
				if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			step := extractStep(tc.marker)
			step = strings.ReplaceAll(step, "/usr/sbin/iptables", filepath.Join(bin, "iptables"))
			step = strings.ReplaceAll(step, "/usr/bin/python3", filepath.Join(bin, "python3"))
			cmd := exec.Command(bash, "-c", "set -euo pipefail\n"+step)
			cmd.Env = []string{"PATH=" + bin, "FIXTURE=" + bin}
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("%v: %s", err, out)
			}
			raw, err := os.ReadFile(filepath.Join(bin, "apt-calls"))
			if tc.wantPkg == "" {
				if err == nil {
					t.Fatalf("unexpected apt-get calls:\n%s", raw)
				}
				return
			}
			if err != nil {
				t.Fatalf("expected apt-get calls, got %v", err)
			}
			lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
			if len(lines) != 2 {
				t.Fatalf("got %d apt-get calls, want 2:\n%s", len(lines), raw)
			}
			if !strings.HasSuffix(lines[0], " update") || !strings.Contains(lines[0], "APT::Update::Error-Mode=any") {
				t.Fatalf("first apt-get call must refresh lists, got: %s", lines[0])
			}
			if !strings.HasPrefix(lines[1], "install ") || !strings.Contains(lines[1], tc.wantPkg) {
				t.Fatalf("second apt-get call must install %s, got: %s", tc.wantPkg, lines[1])
			}
		})
	}
}
