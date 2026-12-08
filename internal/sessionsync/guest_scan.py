"""Read-only scanner/reader for Claude Code and Gemini Antigravity sessions inside a Cage guest."""
import base64
from datetime import datetime, timezone
import gzip
import json
import os
from pathlib import Path
import re
import sqlite3
import struct
import sys
import urllib.parse

ACCOUNT_RE = re.compile(r"^[a-f0-9]{24}$")
MAX_FILE_BYTES = 64 * 1024 * 1024
MAX_GEMINI_DB_BYTES = 256 * 1024 * 1024

GEMINI_PROJECT_DIR = "gemini"

GEMINI_STEP_TYPES = {
    14: "user_input",
    15: "planner_response",
    101: "system_message",
    132: "tool_result",
}

GEMINI_STEP_STATUSES = {
    0: "unspecified",
    1: "pending",
    2: "running",
    3: "done",
    4: "error",
    5: "canceled",
}

GEMINI_ROLES = {
    2: "assistant",
    4: "user",
}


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


def gemini_conversations_dir(home: Path):
    gemini_dir = home / ".gemini"
    ag_dir = gemini_dir / "antigravity"
    conv_dir = ag_dir / "conversations"
    if (
        conv_dir.is_dir()
        and ordinary(gemini_dir)
        and ordinary(ag_dir)
        and ordinary(conv_dir)
    ):
        return conv_dir
    return None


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


def walk_gemini_conversations(conv_dir: Path):
    items = []
    for entry in sorted(conv_dir.iterdir()):
        fname = entry.name
        if not fname.endswith(".db") or fname.endswith(".tmp") or ".orphaned-" in fname:
            continue
        if not ordinary(entry):
            continue
        stem = entry.stem
        if "/" in stem or "\\" in stem or stem in ("", ".", ".."):
            continue
        try:
            st = entry.lstat()
        except OSError:
            continue
        if not os.path.isfile(entry) or st.st_size <= 0:
            continue
        size = int(st.st_size)
        mtime = int(st.st_mtime)
        btime = int(getattr(st, "st_birthtime", 0) or 0)
        wal = conv_dir / (fname + "-wal")
        if ordinary(wal):
            try:
                wst = wal.lstat()
                if os.path.isfile(wal) and wst.st_size > 0:
                    size += int(wst.st_size)
                    mtime = max(mtime, int(wst.st_mtime))
            except OSError:
                pass
        if size > MAX_GEMINI_DB_BYTES:
            continue
        items.append({
            "project_dir": GEMINI_PROJECT_DIR,
            "rel_path": f"{stem}.json",
            "source_path": str(entry),
            "source_type": "gemini",
            "size": size,
            "mtime": mtime,
            "btime": btime,
        })
    return items


# ---------------------------------------------------------------------------
# Minimal Protobuf wire-format decoder for Antigravity conversation SQLite DBs
# ---------------------------------------------------------------------------

def _pb_read_varint(buf: bytes, pos: int):
    res = 0
    shift = 0
    n = len(buf)
    while True:
        if pos >= n:
            raise ValueError("unexpected EOF in varint")
        b = buf[pos]
        pos += 1
        res |= (b & 0x7F) << shift
        if not (b & 0x80):
            return res, pos
        shift += 7
        if shift > 64:
            raise ValueError("varint overflow")


def _pb_decode_fields(buf: bytes):
    """Return list of (field_num, wire_type, value) tuples; returns [] on invalid data."""
    if not buf:
        return []
    pos = 0
    n = len(buf)
    fields = []
    try:
        while pos < n:
            tag, pos = _pb_read_varint(buf, pos)
            field_num = tag >> 3
            wire_type = tag & 0x7
            if field_num == 0 or field_num > 536870911:
                return []
            if wire_type == 0:
                val, pos = _pb_read_varint(buf, pos)
                fields.append((field_num, 0, val))
            elif wire_type == 1:
                if pos + 8 > n:
                    return []
                val = struct.unpack("<Q", buf[pos:pos + 8])[0]
                pos += 8
                fields.append((field_num, 1, val))
            elif wire_type == 2:
                length, pos = _pb_read_varint(buf, pos)
                if pos + length > n:
                    return []
                fields.append((field_num, 2, buf[pos:pos + length]))
                pos += length
            elif wire_type == 5:
                if pos + 4 > n:
                    return []
                val = struct.unpack("<I", buf[pos:pos + 4])[0]
                pos += 4
                fields.append((field_num, 5, val))
            else:
                return []
    except ValueError:
        return []
    return fields


def _pb_first(fields, num: int, wire_type: int):
    for fn, wt, val in fields:
        if fn == num and wt == wire_type:
            return val
    return None


def _pb_all(fields, num: int, wire_type: int):
    return [val for fn, wt, val in fields if fn == num and wt == wire_type]


def _pb_str(raw) -> str:
    if not raw:
        return ""
    return raw.decode("utf-8", errors="replace")


def _pb_timestamp_iso(raw) -> str:
    if not raw:
        return ""
    fs = _pb_decode_fields(raw)
    secs = _pb_first(fs, 1, 0)
    nanos = _pb_first(fs, 2, 0) or 0
    if not isinstance(secs, int) or secs <= 0:
        return ""
    try:
        dt = datetime.fromtimestamp(secs + nanos / 1e9, tz=timezone.utc)
        return dt.isoformat().replace("+00:00", "Z")
    except (OSError, OverflowError, ValueError):
        return ""


def _pb_duration_ms(raw):
    if not raw:
        return None
    fs = _pb_decode_fields(raw)
    secs = _pb_first(fs, 1, 0) or 0
    nanos = _pb_first(fs, 2, 0) or 0
    if not isinstance(secs, int):
        return None
    return int(secs * 1000 + nanos // 1_000_000)


def _json_or_str(text: str):
    if not text:
        return None
    try:
        return json.loads(text)
    except Exception:
        return text


def _extract_printable_texts(buf: bytes, depth: int = 0, limit: int = 16):
    texts = []
    if not buf or depth > 4:
        return texts
    for _, wt, val in _pb_decode_fields(buf):
        if len(texts) >= limit:
            break
        if wt != 2 or not val:
            continue
        try:
            s = val.decode("utf-8")
            if s and all(c.isprintable() or c in "\n\r\t" for c in s):
                texts.append(s)
                continue
        except UnicodeDecodeError:
            pass
        nested = _extract_printable_texts(val, depth + 1, limit - len(texts))
        texts.extend(nested)
    return texts


def _maybe_decompress(raw: bytes, step_format: int) -> bytes:
    if not raw:
        return b""
    if raw[:2] == b"\x1f\x8b":
        try:
            return gzip.decompress(raw)
        except Exception:
            return raw
    return raw


def _parse_trajectory_metadata(raw: bytes) -> dict:
    info = {}
    if not raw:
        return info
    fs = _pb_decode_fields(raw)
    ws_blob = _pb_first(fs, 1, 2)
    if ws_blob:
        wfs = _pb_decode_fields(ws_blob)
        ws = _pb_str(_pb_first(wfs, 1, 2))
        if ws:
            info["workspace"] = ws
        repo_blob = _pb_first(wfs, 3, 2)
        if repo_blob:
            rfs = _pb_decode_fields(repo_blob)
            repo_name = _pb_str(_pb_first(rfs, 1, 2))
            if repo_name:
                info["git_repo"] = repo_name
        branch = _pb_str(_pb_first(wfs, 4, 2))
        if branch:
            info["git_branch"] = branch
    created_at = _pb_timestamp_iso(_pb_first(fs, 2, 2))
    if created_at:
        info["conversation_created_at"] = created_at
    cascade_id = _pb_str(_pb_first(fs, 6, 2))
    if cascade_id:
        info["conversation_id"] = cascade_id
    if "workspace" not in info:
        ws_fallback = _pb_str(_pb_first(fs, 7, 2))
        if ws_fallback:
            info["workspace"] = ws_fallback
    return info


def _parse_step_metadata(raw: bytes) -> dict:
    out = {}
    if not raw:
        return out
    fs = _pb_decode_fields(raw)
    created_at = _pb_timestamp_iso(_pb_first(fs, 1, 2))
    if created_at:
        out["created_at"] = created_at
    role_id = _pb_first(fs, 3, 0)
    if isinstance(role_id, int) and role_id in GEMINI_ROLES:
        out["role"] = GEMINI_ROLES[role_id]
    tc_blob = _pb_first(fs, 4, 2)
    if tc_blob:
        tfs = _pb_decode_fields(tc_blob)
        tc_id = _pb_str(_pb_first(tfs, 1, 2))
        tc_name = _pb_str(_pb_first(tfs, 2, 2))
        tc_args = _pb_str(_pb_first(tfs, 3, 2))
        if tc_id:
            out["tool_call_id"] = tc_id
        if tc_name:
            out["tool_name"] = tc_name
        if tc_args:
            out["tool_arguments"] = _json_or_str(tc_args)
    started_at = _pb_timestamp_iso(_pb_first(fs, 6, 2))
    if started_at:
        out["started_at"] = started_at
    completed_at = _pb_timestamp_iso(_pb_first(fs, 8, 2)) or _pb_timestamp_iso(_pb_first(fs, 7, 2))
    if completed_at:
        out["completed_at"] = completed_at
    usage_blob = _pb_first(fs, 9, 2)
    if usage_blob:
        ufs = _pb_decode_fields(usage_blob)
        usage = {}
        for fnum, key in (
            (1, "model_id"),
            (2, "input_tokens"),
            (3, "output_tokens"),
            (5, "cache_read_tokens"),
            (9, "thinking_tokens"),
            (10, "text_tokens"),
        ):
            val = _pb_first(ufs, fnum, 0)
            if isinstance(val, int):
                usage[key] = val
        resp_id = _pb_str(_pb_first(ufs, 7, 2))
        if resp_id:
            out["response_id"] = resp_id
        if usage:
            out["usage"] = usage
    model_id = _pb_first(fs, 11, 0)
    if isinstance(model_id, int) and model_id > 0:
        out["model_id"] = model_id
    invocation_id = _pb_str(_pb_first(fs, 12, 2))
    if invocation_id:
        out["invocation_id"] = invocation_id
    step_id = _pb_str(_pb_first(fs, 35, 2))
    if step_id:
        out["step_id"] = step_id
    return out


def _open_sqlite_readonly(db_path: Path):
    quoted = urllib.parse.quote(str(db_path), safe="/:")
    uri = f"file:{quoted}?mode=ro"
    try:
        return sqlite3.connect(uri, uri=True, timeout=5.0)
    except sqlite3.OperationalError:
        wal = db_path.parent / (db_path.name + "-wal")
        if not wal.exists() or wal.stat().st_size == 0:
            uri_imm = f"file:{quoted}?mode=ro&immutable=1"
            return sqlite3.connect(uri_imm, uri=True, timeout=5.0)
        raise


def parse_gemini_db(db_path: Path) -> bytes:
    conn = _open_sqlite_readonly(db_path)
    try:
        cur = conn.cursor()
        conv_info = {"conversation_id": db_path.stem}

        try:
            row = cur.execute(
                "SELECT trajectory_id, cascade_id FROM trajectory_meta LIMIT 1"
            ).fetchone()
            if row:
                if row[0]:
                    conv_info["trajectory_id"] = str(row[0])
                if row[1]:
                    conv_info["conversation_id"] = str(row[1])
        except sqlite3.OperationalError:
            pass

        try:
            row = cur.execute(
                "SELECT data FROM trajectory_metadata_blob WHERE id = 'main' LIMIT 1"
            ).fetchone()
            if not row:
                row = cur.execute(
                    "SELECT data FROM trajectory_metadata_blob LIMIT 1"
                ).fetchone()
            if row and row[0]:
                meta_blob = bytes(row[0])
                for k, v in _parse_trajectory_metadata(meta_blob).items():
                    if v and (k not in conv_info or k == "conversation_id"):
                        conv_info[k] = v
        except sqlite3.OperationalError:
            pass

        steps_out = []
        rows = cur.execute(
            "SELECT idx, step_type, status, metadata, error_details, step_payload, step_format "
            "FROM steps ORDER BY idx ASC"
        ).fetchall()

        for idx, step_type, status, meta_blob, err_blob, payload_blob, step_format in rows:
            payload_bytes = _maybe_decompress(bytes(payload_blob) if payload_blob else b"", step_format or 0)
            payload_fields = _pb_decode_fields(payload_bytes)

            meta_bytes = bytes(meta_blob) if meta_blob else (_pb_first(payload_fields, 5, 2) or b"")
            meta_info = _parse_step_metadata(meta_bytes)

            record = {
                "idx": int(idx),
                "conversation_id": conv_info["conversation_id"],
            }
            for k in ("trajectory_id", "conversation_created_at", "workspace", "git_repo", "git_branch"):
                if k in conv_info:
                    record[k] = conv_info[k]

            record["step_type"] = GEMINI_STEP_TYPES.get(step_type, f"step_{step_type}")
            record["step_type_id"] = int(step_type)
            record["status"] = GEMINI_STEP_STATUSES.get(status, f"status_{status}")
            record["status_id"] = int(status)

            if step_type == 14:
                record["role"] = "user"
            elif step_type == 15:
                record["role"] = "assistant"
            elif step_type == 101:
                record["role"] = "system"
            elif step_type == 132:
                record["role"] = "tool"
            elif "role" in meta_info:
                record["role"] = meta_info["role"]

            ts = (
                meta_info.get("created_at")
                or meta_info.get("completed_at")
                or conv_info.get("conversation_created_at")
                or ""
            )
            if ts:
                record["timestamp"] = ts

            for k in (
                "created_at",
                "started_at",
                "completed_at",
                "invocation_id",
                "step_id",
                "response_id",
                "model_id",
                "usage",
                "tool_call_id",
                "tool_name",
                "tool_arguments",
            ):
                if k in meta_info:
                    record[k] = meta_info[k]

            if step_type == 14:
                ui_blob = _pb_first(payload_fields, 19, 2)
                if ui_blob:
                    uifs = _pb_decode_fields(ui_blob)
                    content = _pb_str(_pb_first(uifs, 2, 2))
                    if not content:
                        parts = []
                        for item_blob in _pb_all(uifs, 3, 2):
                            t = _pb_str(_pb_first(_pb_decode_fields(item_blob), 1, 2))
                            if t:
                                parts.append(t)
                        content = "\n".join(parts)
                    if content:
                        record["content"] = content
                    msg_id = _pb_str(_pb_first(uifs, 19, 2))
                    if msg_id:
                        record["message_id"] = msg_id
            elif step_type == 15:
                pr_blob = _pb_first(payload_fields, 20, 2)
                if pr_blob:
                    prfs = _pb_decode_fields(pr_blob)
                    content = _pb_str(_pb_first(prfs, 1, 2)) or _pb_str(_pb_first(prfs, 8, 2))
                    if content:
                        record["content"] = content
                    thinking = _pb_str(_pb_first(prfs, 3, 2))
                    if thinking:
                        record["thinking"] = thinking
                    msg_id = _pb_str(_pb_first(prfs, 6, 2))
                    if msg_id:
                        record["message_id"] = msg_id
                    resp_id = _pb_str(_pb_first(prfs, 15, 2))
                    if resp_id and "response_id" not in record:
                        record["response_id"] = resp_id
                    dur_ms = _pb_duration_ms(_pb_first(prfs, 11, 2))
                    if dur_ms is not None:
                        record["thinking_duration_ms"] = dur_ms
                    tool_calls = []
                    for tc_blob in _pb_all(prfs, 7, 2):
                        tfs = _pb_decode_fields(tc_blob)
                        tc = {}
                        tc_id = _pb_str(_pb_first(tfs, 1, 2))
                        tc_name = _pb_str(_pb_first(tfs, 2, 2))
                        tc_args = _pb_str(_pb_first(tfs, 3, 2))
                        if tc_id:
                            tc["id"] = tc_id
                        if tc_name:
                            tc["name"] = tc_name
                        if tc_args:
                            tc["arguments"] = _json_or_str(tc_args)
                        if tc:
                            tool_calls.append(tc)
                    if tool_calls:
                        record["tool_calls"] = tool_calls
            elif step_type == 101:
                sm_blob = _pb_first(payload_fields, 114, 2)
                if sm_blob:
                    smfs = _pb_decode_fields(sm_blob)
                    content = _pb_str(_pb_first(smfs, 1, 2))
                    if content:
                        record["content"] = content
                    kind = _pb_str(_pb_first(smfs, 3, 2))
                    if kind:
                        record["message_kind"] = kind
            elif step_type == 132:
                tool_blob = _pb_first(payload_fields, 140, 2)
                if tool_blob:
                    tfs = _pb_decode_fields(tool_blob)
                    if "tool_arguments" not in record:
                        kv = {}
                        for kv_blob in _pb_all(tfs, 1, 2):
                            kvfs = _pb_decode_fields(kv_blob)
                            k = _pb_str(_pb_first(kvfs, 1, 2))
                            v = _pb_str(_pb_first(kvfs, 2, 2))
                            if k:
                                kv[k] = v
                        if kv:
                            record["tool_arguments"] = kv
                    res_blob = _pb_first(tfs, 2, 2)
                    if res_blob:
                        rfs = _pb_decode_fields(res_blob)
                        out_text = _pb_str(_pb_first(rfs, 1, 2))
                        if out_text:
                            record["tool_output"] = out_text
                        out_uri = _pb_str(_pb_first(rfs, 7, 2))
                        if out_uri:
                            record["tool_output_uri"] = out_uri
                        any_blob = _pb_first(rfs, 6, 2)
                        if any_blob:
                            type_url = _pb_str(_pb_first(_pb_decode_fields(any_blob), 1, 2))
                            if type_url:
                                record["tool_type_url"] = type_url
            else:
                extra_texts = []
                for fnum, wt, val in payload_fields:
                    if fnum in (1, 4, 5, 158) or wt != 2:
                        continue
                    extra_texts.extend(_extract_printable_texts(val))
                if extra_texts:
                    record["payload_texts"] = extra_texts

            if err_blob:
                err_texts = _extract_printable_texts(bytes(err_blob))
                if err_texts:
                    record["error"] = "\n".join(err_texts)

            steps_out.append(record)

        encoded = json.dumps(steps_out, ensure_ascii=False, separators=(",", ":")).encode("utf-8")
        if len(encoded) > MAX_FILE_BYTES:
            raise ValueError("parsed gemini conversation exceeded size limit")
        return encoded
    finally:
        conn.close()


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
    conv_dir = gemini_conversations_dir(home)
    if conv_dir is not None:
        results.extend(walk_gemini_conversations(conv_dir))
    sys.stdout.write(json.dumps(results, separators=(",", ":")))


def open_validated_file(target_str: str, allowed_roots, gemini_root):
    target = Path(target_str)
    if not target.is_absolute():
        raise ValueError("target must be absolute")
    resolved = target.resolve(strict=True)
    matched_root = None
    is_gemini = False
    if gemini_root is not None:
        try:
            rel = resolved.relative_to(gemini_root)
            if len(rel.parts) == 1 and resolved.name.endswith(".db"):
                matched_root = gemini_root
                is_gemini = True
        except ValueError:
            pass
    if matched_root is None:
        for root in allowed_roots:
            try:
                resolved.relative_to(root)
                matched_root = root
                break
            except ValueError:
                continue
    if matched_root is None:
        raise ValueError("target outside allowed session directories")
    cur = matched_root
    for part in resolved.relative_to(matched_root).parts:
        cur = cur / part
        if cur.is_symlink():
            raise ValueError("symlink not allowed")
    st = resolved.lstat()
    limit = MAX_GEMINI_DB_BYTES if is_gemini else MAX_FILE_BYTES
    if not resolved.is_file() or st.st_size > limit:
        raise ValueError("invalid file")
    return resolved, is_gemini


def read_validated_bytes(target_str: str, allowed_roots, gemini_root) -> bytes:
    resolved, is_gemini = open_validated_file(target_str, allowed_roots, gemini_root)
    if is_gemini:
        return parse_gemini_db(resolved)
    data = resolved.read_bytes()
    if len(data) > MAX_FILE_BYTES:
        raise ValueError("file exceeded limit")
    return data


def cmd_read(target_str: str):
    home = Path.home()
    allowed_roots = [root.resolve() for _, root in project_roots(home)]
    conv_dir = gemini_conversations_dir(home)
    gemini_root = conv_dir.resolve() if conv_dir is not None else None
    try:
        resolved, is_gemini = open_validated_file(target_str, allowed_roots, gemini_root)
    except Exception as e:
        raise SystemExit(str(e))
    if is_gemini:
        try:
            sys.stdout.buffer.write(parse_gemini_db(resolved))
        except Exception as e:
            raise SystemExit(str(e))
        return
    with resolved.open("rb") as f:
        while True:
            buf = f.read(65536)
            if not buf:
                break
            sys.stdout.buffer.write(buf)


def cmd_read_batch(encoded_paths: str):
    home = Path.home()
    allowed_roots = [root.resolve() for _, root in project_roots(home)]
    conv_dir = gemini_conversations_dir(home)
    gemini_root = conv_dir.resolve() if conv_dir is not None else None
    paths = json.loads(base64.b64decode(encoded_paths.encode("ascii")).decode("utf-8"))
    out = sys.stdout.buffer
    for target_str in paths:
        try:
            data = read_validated_bytes(target_str, allowed_roots, gemini_root)
            out.write(f"OK {len(data)}\n".encode("ascii"))
            out.write(data)
        except Exception as e:
            msg = str(e).replace("\n", " ")[:256]
            out.write(f"ERR {msg}\n".encode("utf-8"))
    out.flush()


def cmd_parse_gemini(target_str: str):
    target = Path(target_str)
    if not target.is_absolute() or not target.name.endswith(".db") or target.is_symlink():
        raise SystemExit("invalid gemini db path")
    resolved = target.resolve(strict=True)
    st = resolved.lstat()
    if not resolved.is_file() or st.st_size > MAX_GEMINI_DB_BYTES:
        raise SystemExit("invalid gemini db file")
    try:
        sys.stdout.buffer.write(parse_gemini_db(resolved))
    except Exception as e:
        raise SystemExit(str(e))


def main():
    if len(sys.argv) < 2:
        raise SystemExit("usage: list | read <path> | read-batch <b64-json-paths> | parse-gemini <path>")
    if sys.argv[1] == "list":
        cmd_list()
    elif sys.argv[1] == "read" and len(sys.argv) == 3:
        cmd_read(sys.argv[2])
    elif sys.argv[1] == "read-batch" and len(sys.argv) == 3:
        cmd_read_batch(sys.argv[2])
    elif sys.argv[1] == "parse-gemini" and len(sys.argv) == 3:
        cmd_parse_gemini(sys.argv[2])
    else:
        raise SystemExit("invalid arguments")


if __name__ == "__main__":
    main()
