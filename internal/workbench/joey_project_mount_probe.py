# coding: utf-8
import errno
import hashlib
import os
import select
import signal
import socket
import sys


def mount_field(value):
    return value.replace(b"\\", br"\134").replace(b" ", br"\040").replace(b"\t", br"\011").replace(b"\n", br"\012")


def mount_table(target):
    exact, nested = [], False
    with open("/proc/self/mountinfo", "rb") as table:
        if not table.peek(1):
            raise ValueError("客机挂载表为空")
        for line in table:
            left, right = line.rstrip(b"\n").split(b" - ", 1)
            fields = left.split(b" ")
            if fields[4] == target:
                kind, source, _ = right.split(b" ", 2)
                exact.append((fields[0], fields[3], kind, source))
            elif fields[4].startswith(target + b"/"):
                nested = True
    return exact, nested


def inspect(path, source, exact, nested):
    if not path.startswith(b"/") or any(c in (b"", b".", b"..") for c in path[1:].split(b"/")):
        return "blocked"
    if exact and (len(exact) != 1 or exact[0][1:] != (b"/", b"fuse.sshfs", mount_field(source))):
        return "blocked"
    flags = os.O_PATH | os.O_NOFOLLOW | os.O_DIRECTORY
    fd = os.open(b"/", flags)
    try:
        for component in path[1:].split(b"/"):
            try:
                child = os.open(component, flags, dir_fd=fd)
            except FileNotFoundError:
                if exact or nested:
                    raise
                return "missing"
            except NotADirectoryError:
                return "blocked"
            os.close(fd)
            fd = child
        if exact:
            # 同路径的记录也可能被祖先挂载遮住。确认实际打开的目录属于该挂载，再对它发起查询。
            with open(f"/proc/self/fdinfo/{fd}", "rb") as info:
                mount_id = next(line.split()[1] for line in info if line.startswith(b"mnt_id:"))
            if mount_id != exact[0][0]:
                return "blocked"
            try:
                os.lstat(".cage-probe-" + os.urandom(16).hex(), dir_fd=fd)
            except FileNotFoundError:
                pass
            except OSError as error:
                if error.errno != errno.ENOTCONN:
                    raise
                return "blocked" if nested else "stale"
            return "healthy"
        if nested:
            return "blocked"
        directory = os.open(b".", os.O_RDONLY | os.O_DIRECTORY, dir_fd=fd)
        try:
            with os.scandir(directory) as entries:
                return "missing" if next(entries, None) is None else "blocked"
        finally:
            os.close(directory)
    finally:
        os.close(fd)


def probe(path, source):
    target = mount_field(path)
    before = mount_table(target)
    status = inspect(path, source, *before)
    if mount_table(target) != before:
        raise RuntimeError("项目挂载在探测期间发生变化")
    return status


def bounded_probe(path, source):
    # FUSE 可能在内核里不可中断地等待。子进程不持有 SSH 管道；未退出前独占该路径的探测名。
    with socket.socket(socket.AF_UNIX, socket.SOCK_DGRAM) as lock:
        if sys.platform == "linux":
            lock.bind(b"\0cage-project-probe-" + hashlib.sha256(path).hexdigest().encode())
        reader, writer = os.pipe()
        pid = os.fork()
        if pid == 0:
            os.close(reader)
            os.closerange(0, 3)
            try:
                os.write(writer, probe(path, source).encode())
            finally:
                os._exit(0)
        os.close(writer)
        try:
            if not select.select([reader], [], [], 4)[0]:
                os.kill(pid, signal.SIGKILL)
                raise TimeoutError("客机项目挂载未及时应答")
            result = os.read(reader, 64)
            os.waitpid(pid, 0)
            if not result:
                raise RuntimeError("无法确认客机项目挂载状态")
            return result.decode()
        finally:
            os.close(reader)


print(bounded_probe(*map(os.fsencode, sys.argv[1:])))
