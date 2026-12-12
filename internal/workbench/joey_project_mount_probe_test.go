//go:build !windows

package workbench

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"

	"al.essio.dev/pkg/shellescape"
)

type joeyProbeGuest struct {
	*localGuest
	prelude string
}

func newJoeyProbeGuest(t *testing.T) *localGuest {
	t.Helper()
	if _, err := exec.LookPath("timeout"); err != nil {
		if _, err := exec.LookPath("gtimeout"); err != nil {
			t.Skip("本机未安装 GNU timeout，无法运行 Linux 客机探测用例")
		}
	}
	return newLocalGuest(t)
}

func (g joeyProbeGuest) QuickInput(ctx context.Context, script string, input []byte, limit int) ([]byte, string, error) {
	timeout, err := exec.LookPath("timeout")
	if err != nil {
		timeout, err = exec.LookPath("gtimeout")
		if err != nil {
			return nil, "", err
		}
	}
	script = strings.Replace(script, "exec timeout ", "exec "+shellescape.Quote(timeout)+" ", 1)
	out, stderr, err := g.localGuest.QuickInput(ctx, script, append([]byte("# coding: utf-8\n"+g.prelude), input...), limit)
	if err != nil {
		err = fmt.Errorf("%w: %s", err, stderr)
	}
	return out, stderr, err
}

const joeyProbeFixture = `
import builtins, errno, io, os
real_open = builtins.open
def fixture_open(path, *args, **kwargs):
    if path == "/proc/self/mountinfo":
        return io.BufferedReader(io.BytesIO(next(tables).encode()))
    if path.startswith("/proc/self/fdinfo/"):
        return io.BytesIO(b"pos:\t0\nmnt_id:\t23\n")
    return real_open(path, *args, **kwargs)
builtins.open = fixture_open
os.O_PATH = getattr(os, "O_PATH", os.O_RDONLY)
`

func TestJoeyProjectMountProbe(t *testing.T) {
	guest := newJoeyProbeGuest(t)
	path := filepath.Join(guest.home, "项目 mount's\\test\tline\nend")
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	escaped := strings.NewReplacer("\\", `\134`, " ", `\040`, "\t", `\011`, "\n", `\012`).Replace(path)
	root := "1 0 0:1 / / rw - rootfs rootfs rw\n"
	own := "23 1 0:12 / " + escaped + " rw shared:1 - fuse.sshfs :" + escaped + " rw\n"
	differentID := strings.Replace(own, "23 1", "24 1", 1)
	for _, tc := range []struct {
		name, table, next, fault string
		want                     joeyProjectMountStatus
	}{
		{"empty directory", "", "", "", joeyMountMissing},
		{"neighbor is not target", strings.Replace(own, escaped+" rw", escaped+"extra rw", 1), "", "", joeyMountMissing},
		{"expected live share", own, "", "", joeyMountHealthy},
		{"different source", strings.Replace(own, ":"+escaped, ":/other", 1), "", "", joeyMountBlocked},
		{"different filesystem", strings.Replace(own, "fuse.sshfs", "fuse.other", 1), "", "", joeyMountBlocked},
		{"subdirectory bind mount", strings.Replace(own, "0:12 / ", "0:12 /sub ", 1), "", "", joeyMountBlocked},
		{"stacked mounts", own + differentID, "", "", joeyMountBlocked},
		{"hidden mount", differentID, "", "", joeyMountBlocked},
		{"disconnected lookup", own, "", "ENOTCONN", joeyMountStale},
		{"stale with child mount", own + strings.Replace(own, "/ "+escaped+" rw", "/ "+escaped+"/child rw", 1), "", "ENOTCONN", joeyMountBlocked},
		{"I/O error is ambiguous", own, "", "EIO", ""},
		{"lookup denied", own, "", "EACCES", ""},
		{"timeout", own, "", "ETIMEDOUT", ""},
		{"replaced during lookup", own, differentID, "ENOTCONN", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			after := tc.table
			if tc.next != "" {
				after = tc.next
			}
			prelude := "tables = iter([" + strconv.QuoteToASCII(root+tc.table) + "," + strconv.QuoteToASCII(root+after) + "])\n" + joeyProbeFixture
			if tc.fault != "" {
				prelude += "def failed_lookup(*args, **kwargs): raise OSError(errno." + tc.fault + ", 'fixture')\nos.lstat = failed_lookup\n"
			}
			got, err := joeyProbeMount(t.Context(), joeyProbeGuest{guest, prelude}, path)
			if got != tc.want || (err != nil) != (tc.want == "") {
				t.Fatalf("got %q, %v; want %q", got, err, tc.want)
			}
		})
	}
	t.Run("negative cache cannot hide a disconnect", func(t *testing.T) {
		prelude := "import itertools\ntables = itertools.repeat(" + strconv.QuoteToASCII(root+own) + ")\n" + joeyProbeFixture + `
def cached_lookup(name, **kwargs):
    cache = os.path.join(os.environ["HOME"], "cached-name")
    if not os.path.exists(cache):
        with real_open(cache, "w") as f: f.write(name)
    with real_open(cache) as f:
        if f.read() == name: raise FileNotFoundError
    raise OSError(errno.ENOTCONN, "fixture")
os.lstat = cached_lookup
`
		for _, want := range []joeyProjectMountStatus{joeyMountHealthy, joeyMountStale} {
			got, err := joeyProbeMount(t.Context(), joeyProbeGuest{guest, prelude}, path)
			if err != nil || got != want {
				t.Fatalf("got %q, %v; want %q", got, err, want)
			}
		}
	})
}

func TestJoeyProjectMountProbeConflicts(t *testing.T) {
	guest := joeyProbeGuest{newJoeyProbeGuest(t), "import itertools\ntables = itertools.repeat('1 0 0:1 / / rw - rootfs rootfs rw\\n')\n" + joeyProbeFixture}
	data := filepath.Join(guest.home, "data")
	if err := os.WriteFile(data, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(guest.home, "link")
	if err := os.Symlink(guest.home, link); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{guest.home, data, link, filepath.Join(link, "missing-child")} {
		if got, err := joeyProbeMount(t.Context(), guest, path); err != nil || got != joeyMountBlocked {
			t.Errorf("%s: got %q, %v", path, got, err)
		}
	}
	if got, err := os.ReadFile(data); err != nil || string(got) != "keep" {
		t.Fatal("底层数据被改动", err)
	}
}

func TestJoeyProjectMountProbeTransportFailure(t *testing.T) {
	guest := joeyProbeGuest{newJoeyProbeGuest(t), "print('stale'); raise SystemExit(255)\n"}
	if got, err := joeyProbeMount(t.Context(), guest, guest.home); err == nil || got != "" {
		t.Fatalf("failed command returned %q, %v", got, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if got, err := joeyProbeMount(ctx, guest, guest.home); !errors.Is(err, context.Canceled) || got != "" {
		t.Fatalf("canceled command returned %q, %v", got, err)
	}
}

func TestJoeyProjectMountProbeUnavailableMountTable(t *testing.T) {
	guest := joeyProbeGuest{newJoeyProbeGuest(t), "import itertools\ntables = itertools.repeat('')\n" + joeyProbeFixture}
	if got, err := joeyProbeMount(t.Context(), guest, guest.home); err == nil || got != "" {
		t.Fatalf("empty mount table returned %q, %v", got, err)
	}
}

func TestJoeyProjectMountProbeSharedInputUTF8(t *testing.T) {
	guest := newLocalGuest(t)
	s := &Server{}
	link := s.link()
	t.Cleanup(link.session.close)
	start := func(ctx context.Context) *exec.Cmd {
		return exec.CommandContext(ctx, "python3", "-I", "-u", "-c", guestSessionServer)
	}
	ctx := t.Context()
	if _, sent, err := link.session.run(ctx, ctx, start, "true"); !sent || err != nil {
		t.Fatal("无法启动隔离的客机控制进程", err)
	}
	header, body, _ := bytes.Cut(joeyProjectMountProbe, []byte("\n"))
	fixture := "\n#" + strings.Repeat("x", 1021) + "项目\nimport itertools\ntables = itertools.repeat('1 0 0:1 / / rw - rootfs rootfs rw\\n')\n" + joeyProbeFixture
	input := append([]byte(string(header)+fixture), body...)
	out, stderr, err := link.QuickInput(ctx, "exec /usr/bin/python3 -I - "+shellescape.Quote(guest.home)+" :unused", input, 128)
	if err != nil || string(out) != "missing\n" {
		t.Fatalf("共享客机 stdin：%q，%v，%s", out, err, stderr)
	}
}

func TestJoeyProjectMountProbeGuestTimeout(t *testing.T) {
	guest := joeyProbeGuest{newJoeyProbeGuest(t), `
import os, signal, time
signal.signal(signal.SIGTERM, signal.SIG_IGN)
with open("probe.pid", "w") as f: f.write(str(os.getpid()))
time.sleep(90)
`}
	got, err := joeyProbeMount(t.Context(), guest, guest.home)
	var exit *exec.ExitError
	if got != "" || !errors.As(err, &exit) {
		t.Fatalf("guest timeout: %q, %v", got, err)
	}
	raw, err := os.ReadFile(filepath.Join(guest.home, "probe.pid"))
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(string(raw))
	if err != nil || syscall.Kill(pid, 0) != syscall.ESRCH {
		t.Fatal("客机超时后探测子进程仍存在", pid)
	}
}

func TestJoeyProjectMountProbeLinuxKernel(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("需要 Linux mountinfo 和 O_PATH")
	}
	guest := newLocalGuest(t)
	if got, err := joeyProbeMount(t.Context(), guest, guest.home); err != nil || got != joeyMountMissing {
		t.Fatalf("empty directory: %q, %v", got, err)
	}
}
