"""Read-only scanner/reader for Claude Code project sessions inside a Cage guest."""
import datetime as dt
import json
import os
from pathlib import Path
import re
import sys

ACCOUNT_RE = re.compile(r"^[a-f0-9]{24}$")
TZ_SHANGHAI = dt.timezone(dt.timedelta(hours=8))
MAX_FILE_BYTES = 64 * 1024 * 1024
PEEK_BYTES = 64 * 1024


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


def created_date_for(path: Path, st) -> str:
    if path.suffix == ".jsonl":
        try:
            with path.open("rb") as f:
                chunk = f.read(PEEK_BYTES)
            for raw_line in chunk.splitlines():
                raw_line = raw_line.strip()
                if not raw_line:
                    continue
                try:
                    row = json.loads(raw_line)
                except Exception:
                    continue
                if not isinstance(row, dict):
                    continue
                ts = row.get("timestamp")
                if isinstance(ts, str) and ts:
                    try:
                        parsed = dt.datetime.fromisoformat(ts.replace("Z", "+00:00"))
                        if parsed.tzinfo is None:
                            parsed = parsed.replace(tzinfo=dt.timezone.utc)
                        return parsed.astimezone(TZ_SHANGHAI).strftime("%Y-%m-%d")
                    except Exception:
                        continue
        except OSError:
            pass
    ts_sec = getattr(st, "st_birthtime", 0) or st.st_mtime
    return dt.datetime.fromtimestamp(ts_sec, tz=TZ_SHANGHAI).strftime("%Y-%m-%d")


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
            items.append({
                "project_dir": project_name,
                "rel_path": rel,
                "source_path": str(full),
                "size": int(st.st_size),
                "mtime": int(st.st_mtime),
                "created_date": created_date_for(full, st),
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


def cmd_read(target_str: str):
    home = Path.home()
    target = Path(target_str)
    if not target.is_absolute():
        raise SystemExit("target must be absolute")
    allowed_roots = [root.resolve() for _, root in project_roots(home)]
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
        raise SystemExit("target outside projects directory")
    # Walk components from root to target ensuring no symlink traversal.
    cur = matched_root
    for part in resolved.relative_to(matched_root).parts:
        cur = cur / part
        if cur.is_symlink():
            raise SystemExit("symlink not allowed")
    st = resolved.lstat()
    if not resolved.is_file() or st.st_size > MAX_FILE_BYTES:
        raise SystemExit("invalid file")
    with resolved.open("rb") as f:
        while True:
            buf = f.read(65536)
            if not buf:
                break
            sys.stdout.buffer.write(buf)


def main():
    if len(sys.argv) < 2:
        raise SystemExit("usage: list | read <path>")
    if sys.argv[1] == "list":
        cmd_list()
    elif sys.argv[1] == "read" and len(sys.argv) == 3:
        cmd_read(sys.argv[2])
    else:
        raise SystemExit("invalid arguments")


if __name__ == "__main__":
    main()
