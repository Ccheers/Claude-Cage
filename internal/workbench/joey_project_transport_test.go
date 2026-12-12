package workbench

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"syscall"
	"testing"
	"time"

	"github.com/Lee-xeo/Claude-Cage/internal/diagnostics"
)

func TestJoeyProjectTransportUnknownAndRedactedReasons(t *testing.T) {
	if got := joeySSHExitStatus(nil); got != "unknown" {
		t.Fatalf("缺少子进程状态时得到 %q", got)
	}
	for _, tc := range []struct {
		err  error
		want string
	}{
		{&os.PathError{Op: "open", Path: "private-path", Err: os.ErrPermission}, "permission_denied"},
		{errors.New("private-error-text"), "other_error"},
	} {
		if got := joeySFTPEndReason(tc.err); got != tc.want {
			t.Fatalf("期望 %q，实际 %q", tc.want, got)
		}
	}
}

func TestJoeyProjectTransportExitDiagnostics(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("测试子进程使用 POSIX shell 和信号")
	}
	for _, tc := range []struct {
		name, script, sftp, ssh string
	}{
		{"clean", "exit 0", "eof", "exit:0"},
		{"truncated", `printf 'x'; printf 'private-stderr' >&2; exit 23`, "unexpected_eof", "exit:23"},
		{"cleanup", `exec 1>&-; exec sleep 30`, "eof", fmt.Sprintf("signal:%d", syscall.SIGKILL)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := diagnostics.New(t.TempDir())
			previous := diagnostics.Default()
			diagnostics.SetDefault(store)
			t.Cleanup(func() { diagnostics.SetDefault(previous) })
			share, err := startProjectTransport(exec.Command("sh", "-c", tc.script), t.TempDir(), nil)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(share.close)
			select {
			case <-share.done:
			case <-time.After(5 * time.Second):
				t.Fatal("等待传输结束超时")
			}
			if share.cmd.ProcessState == nil {
				t.Fatal("done 在子进程回收前关闭")
			}
			events, err := store.EventsSince(time.Time{}, "project-share")
			if err != nil {
				t.Fatal(err)
			}
			want := fmt.Sprintf("传输结束 pid=%d sftp=%s ssh_after_cleanup=%s", share.cmd.Process.Pid, tc.sftp, tc.ssh)
			if len(events) != 1 || events[0].Level != "info" || events[0].Message != want {
				t.Fatalf("期望只记录退出事实 %q，实际 %+v", want, events)
			}
		})
	}
}
