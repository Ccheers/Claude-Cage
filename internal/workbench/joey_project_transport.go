package workbench

import (
	"errors"
	"fmt"
	"io"
	"os"
	"syscall"

	"github.com/Lee-xeo/Claude-Cage/internal/diagnostics"
	"github.com/lima-vm/sshocker/pkg/reversesshfs"
)

func (p *projectShare) serveJoeyProjectTransport(path string, owner *reversesshfs.Owner) {
	defer close(p.done)
	var err error
	if owner != nil {
		err = reversesshfs.ServeConfinedAs(p.transport, path, *owner, false, nil)
	} else {
		err = reversesshfs.ServeConfined(p.transport, path, false, nil)
	}
	p.stop()
	_ = p.cmd.Wait()
	// stop 可能主动 kill；Wait 之后看到的信号不能用作断线原因。
	diagnostics.Log("info", "project-share", fmt.Sprintf("传输结束 pid=%d sftp=%s ssh_after_cleanup=%s",
		p.cmd.Process.Pid, joeySFTPEndReason(err), joeySSHExitStatus(p.cmd.ProcessState)))
}

func joeySFTPEndReason(err error) string {
	switch {
	case err == nil:
		return "ok"
	case errors.Is(err, io.EOF):
		return "eof"
	case errors.Is(err, io.ErrUnexpectedEOF):
		return "unexpected_eof"
	case errors.Is(err, os.ErrClosed), errors.Is(err, io.ErrClosedPipe):
		return "closed"
	case errors.Is(err, os.ErrNotExist):
		return "not_found"
	case errors.Is(err, os.ErrPermission):
		return "permission_denied"
	default:
		return "other_error"
	}
}

func joeySSHExitStatus(state *os.ProcessState) string {
	if state != nil {
		if status, ok := state.Sys().(syscall.WaitStatus); ok && status.Signaled() {
			return fmt.Sprintf("signal:%d", status.Signal())
		}
		if code := state.ExitCode(); code != -1 {
			return fmt.Sprintf("exit:%d", code)
		}
	}
	return "unknown"
}
