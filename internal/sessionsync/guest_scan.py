"""Read-only scanner/reader for Claude Code project sessions inside a Cage guest."""
import base64
import json
import os
from pathlib import Path
import re
import sys

ACCOUNT_RE = re.compile(r"^[a-f0-9]{24}$")
MAX_FILE_BYTES = 64 * 1024 * 1024


def ordinary(path: Path) -> bool:
    return not path.is_symlink()


def project_roots(home: Path):
    roots = []
    default_projects = home / ".claude" / "projects"
    if default_projects.is_dir() and ordinary(home / ".claude") and ordinary(default_projects):
        roots.append(("", default_projects))
    for base_name in ("workbench", "cage"):
        accounts = home / ".local" / "share" / base_name / "accounts"
        if not accounts.is_dir() or not ordinary(accounts):
            continue
        for entry in sorted(accounts.iterdir()):
            if not ACCOUNT_RE.fullmatch(entry.name) or not ordinary(entry) or not entry.is_dir():
                continue
            proj = entry / "config" / "projects"
            if proj.is_dir() and ordinary(entry / "config") and ordinary(proj):
                roots.append((f"account-{entry.name}--", proj))
    return roots


def walk_project(prefix: str, project_path: Path):
    items = []
    project_name = prefix + project_path.name
    if "/" in project_name or "\\" in project_name or project_name in ("", ".", ".."):
        return items
    for dirpath, dirnames, filenames in os.walk(project_path, followlinks=False):
        current = Path(dirpath)
        dirnames[:] = sorted(d for d in dirnames if ordinary(current / d))
        for fname in sorted(filenames):
            if fname.endswith(".tmp") or ".orphaned-" in fname:
                continue
            full = current / fname
            if not ordinary(full):
                continue
            try:
                st = full.lstat()
            except OSError:
                continue
            if not os.path.isfile(full) or st.st_size <= 0 or st.st_size > MAX_FILE_BYTES:
                continue
            rel = full.relative_to(project_path).as_posix()
            btime = int(getattr(st, "st_birthtime", 0) or 0)
            items.append({
                "project_dir": project_name,
                "rel_path": rel,
                "source_path": str(full),
                "size": int(st.st_size),
                "mtime": int(st.st_mtime),
                "btime": btime,
            })
    return items


def cmd_list():
    home = Path.home()
    results = []
    seen_real_roots = set()
    for prefix, root in project_roots(home):
        key = str(root.resolve())
        if key in seen_real_roots:
            continue
        seen_real_roots.add(key)
        for proj in sorted(root.iterdir()):
            if not ordinary(proj) or not proj.is_dir():
                continue
            results.extend(walk_project(prefix, proj))
    sys.stdout.write(json.dumps(results, separators=(",", ":")))


def open_validated_file(target_str: str, allowed_roots):
    target = Path(target_str)
    if not target.is_absolute():
        raise ValueError("target must be absolute")
    resolved = target.resolve(strict=True)
    matched_root = None
    for root in allowed_roots:
        try:
            resolved.relative_to(root)
            matched_root = root
            break
        except ValueError:
            continue
    if matched_root is None:
        raise ValueError("target outside projects directory")
    cur = matched_root
    for part in resolved.relative_to(matched_root).parts:
        cur = cur / part
        if cur.is_symlink():
            raise ValueError("symlink not allowed")
    st = resolved.lstat()
    if not resolved.is_file() or st.st_size > MAX_FILE_BYTES:
        raise ValueError("invalid file")
    return resolved, int(st.st_size)


def cmd_read(target_str: str):
    home = Path.home()
    allowed_roots = [root.resolve() for _, root in project_roots(home)]
    try:
        resolved, _ = open_validated_file(target_str, allowed_roots)
    except Exception as e:
        raise SystemExit(str(e))
    with resolved.open("rb") as f:
        while True:
            buf = f.read(65536)
            if not buf:
                break
            sys.stdout.buffer.write(buf)


def cmd_read_batch(encoded_paths: str):
    home = Path.home()
    allowed_roots = [root.resolve() for _, root in project_roots(home)]
    paths = json.loads(base64.b64decode(encoded_paths.encode("ascii")).decode("utf-8"))
    out = sys.stdout.buffer
    for target_str in paths:
        try:
            resolved, _ = open_validated_file(target_str, allowed_roots)
            data = resolved.read_bytes()
            if len(data) > MAX_FILE_BYTES:
                raise ValueError("file exceeded limit")
            out.write(f"OK {len(data)}\n".encode("ascii"))
            out.write(data)
        except Exception as e:
            msg = str(e).replace("\n", " ")[:256]
            out.write(f"ERR {msg}\n".encode("utf-8"))
    out.flush()


def main():
    if len(sys.argv) < 2:
        raise SystemExit("usage: list | read <path> | read-batch <b64-json-paths>")
    if sys.argv[1] == "list":
        cmd_list()
    elif sys.argv[1] == "read" and len(sys.argv) == 3:
        cmd_read(sys.argv[2])
    elif sys.argv[1] == "read-batch" and len(sys.argv) == 3:
        cmd_read_batch(sys.argv[2])
    else:
        raise SystemExit("invalid arguments")


if __name__ == "__main__":
    main()
