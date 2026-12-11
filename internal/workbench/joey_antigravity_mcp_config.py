import json
import os
import tempfile
from pathlib import Path


def write_antigravity_json(path, value, original=None):
    path.parent.mkdir(mode=0o700, parents=True, exist_ok=True)
    if path.is_symlink():
        raise OSError("refusing to modify a symbolic link")
    try:
        current = path.read_bytes()
    except FileNotFoundError:
        current = None
    if original is not None and current != original:
        raise OSError("Antigravity MCP configuration changed during synchronization")
    if current is not None and current == json.dumps(value, indent=2).encode():
        os.chmod(path, 0o600)
        return
    descriptor, temporary = tempfile.mkstemp(dir=path.parent, prefix="." + path.name + ".")
    try:
        with os.fdopen(descriptor, "w", encoding="utf-8") as output:
            json.dump(value, output, indent=2)
        os.chmod(temporary, 0o600)
        if current is None:
            os.link(temporary, path)
            os.unlink(temporary)
        else:
            if path.read_bytes() != current:
                raise OSError("Antigravity MCP configuration changed during synchronization")
            os.replace(temporary, path)
    except BaseException:
        os.unlink(temporary)
        raise


def read_antigravity_json(path):
    if path.is_symlink():
        raise OSError("refusing to read a symbolic link")
    try:
        raw = path.read_bytes()
    except FileNotFoundError:
        return {}, None
    value = json.loads(raw)
    if not isinstance(value, dict):
        raise ValueError("Antigravity MCP configuration must be a JSON object")
    return value, raw


def sync_antigravity_mcp_config(home, action, entry):
    server_name = "computer"
    directory = home / ".gemini" / "config"
    config_path = directory / "mcp_config.json"
    state_path = directory / ".cage-mcp-managed.json"
    if directory.is_symlink() or directory.parent.is_symlink():
        raise OSError("refusing to modify a symbolic-link Antigravity config directory")
    if state_path.is_symlink():
        raise OSError("refusing to read a symbolic-link Antigravity ownership record")

    try:
        state = json.loads(state_path.read_text(encoding="utf-8"))
    except FileNotFoundError:
        state = {}
    if not isinstance(state, dict):
        raise ValueError("Antigravity MCP ownership record is invalid")

    config, original = read_antigravity_json(config_path)
    servers = config.get("mcpServers", {})
    if not isinstance(servers, dict):
        raise ValueError("Antigravity mcpServers must be an object")
    managed = state.get(server_name)
    current = servers.get(server_name)
    if action == "remove":
        if managed is not None and current == managed:
            del servers[server_name]
            if servers:
                config["mcpServers"] = servers
            else:
                config.pop("mcpServers", None)
            write_antigravity_json(config_path, config, original)
        state.pop(server_name, None)
    elif current is None or (managed is not None and current == managed):
        servers[server_name] = entry
        config["mcpServers"] = servers
        write_antigravity_json(config_path, config, original)
        state[server_name] = entry

    if state:
        write_antigravity_json(state_path, state)
    elif state_path.exists() and not state_path.is_symlink():
        state_path.unlink()
