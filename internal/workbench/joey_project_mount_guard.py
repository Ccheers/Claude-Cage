import os
import signal
import stat
import sys


def mount_id(fd):
    with open(f"/proc/self/fdinfo/{fd}", "rb") as info:
        return next(int(line.split()[1]) for line in info if line.startswith(b"mnt_id:"))


def open_private(parts, create):
    flags = os.O_PATH | os.O_NOFOLLOW | os.O_DIRECTORY
    fd = os.open("/", flags)
    root_mount = mount_id(fd)
    for part in parts:
        parent = os.fstat(fd)
        writable = parent.st_mode & 0o022
        if parent.st_uid != 0 or (writable and not parent.st_mode & stat.S_ISVTX):
            raise ValueError("祖先目录可被普通用户修改")
        try:
            child = os.open(part, flags, dir_fd=fd)
        except FileNotFoundError:
            if not create:
                raise
            os.mkdir(part, 0o755, dir_fd=fd)
            child = os.open(part, flags, dir_fd=fd)
        if mount_id(child) != root_mount:
            raise ValueError("目录不在客机根挂载内")
        # sticky 目录里的非 root 属主仍可移走自己的目录项。
        if writable and os.fstat(child).st_uid != 0:
            raise ValueError("目录项可被普通用户替换")
        os.close(fd)
        fd = child
    return fd


def require_empty(fd):
    # 两次枚举不能复用同一打开描述；overlayfs 可能仍返回上一次的目录项缓存。
    scan = os.open(".", os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW, dir_fd=fd)
    try:
        with os.scandir(scan) as entries:
            if next(entries, None) is not None:
                raise ValueError("底层目录已有内容")
    finally:
        os.close(scan)


def guard(path):
    caller_uid = int(os.environ["SUDO_UID"])
    if caller_uid <= 0:
        raise ValueError("无法确认原普通调用用户")
    parts = path.split("/")
    if parts.pop(0) != "" or not parts or any(p in ("", ".", "..") for p in parts):
        raise ValueError("不是客机目录的绝对路径")
    pinned = open_private(parts, True)
    fd = os.open(".", os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW, dir_fd=pinned)
    before = os.fstat(fd)
    if mount_id(fd) != mount_id(pinned) or not os.path.samestat(before, os.fstat(pinned)):
        raise ValueError("目录身份已改变")
    if before.st_uid not in (0, caller_uid):
        raise ValueError("底层目录属于其他客机用户，需人工确认")
    require_empty(fd)
    owner = (before.st_uid, before.st_gid)
    mode = stat.S_IMODE(before.st_mode)
    try:
        if owner != (0, 0):
            os.fchown(fd, 0, 0)
        if mode != 0o755:
            os.fchmod(fd, 0o755)
        require_empty(fd)
        current = open_private(parts, False)
        after = os.fstat(current)
        if (mount_id(current) != mount_id(fd) or not os.path.samestat(after, before)
                or (after.st_uid, after.st_gid, stat.S_IMODE(after.st_mode)) != (0, 0, 0o755)):
            raise ValueError("无法确认当前目录仍受保护")
    except BaseException:
        # 只回滚被锁定的底层 inode；即使路径已经变化，也不追随新目标。
        if owner != (0, 0):
            os.fchown(fd, *owner)
        if owner != (0, 0) or mode != 0o755:
            os.fchmod(fd, mode)
        raise


def timed_out(signum, frame):
    raise TimeoutError("准备挂载目录超时")


signal.signal(signal.SIGALRM, timed_out)
signal.alarm(4)
guard(sys.argv[1])
