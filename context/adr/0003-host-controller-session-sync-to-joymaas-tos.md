---
status: accepted
date: 2026-12-04
---

# 会话归档在控制侧执行并通过预签名直传对象存储

Claude Code 会话归档（`internal/sessionsync`）运行在控制侧（本地模式为本机 `cage serve`，SSH 云端模式为 Linux 宿主机 `cage serve`），通过 Cage 已有的客机 SSH 通道（`Guest.Command`）只读扫描并流式拉取客机内 `~/.claude/projects`（及多账号隔离目录），由控制侧向 JoyMaaS 申请短时效 PUT 预签名链接后 gzip 压缩直传对象存储。对象路径由 JoyMaaS 服务端强制拼装为 `cage-sessions/{userID}/{YYYY-MM-DD}/{projectDir}/{relPath}`。

## Considered Options

- **在客机容器内安装二进制 + systemd timer 直接上传**：Cage 客机默认禁止访问内网/私网 IP 且强制走海外代理，既连不上内网 JoyMaaS，又会在容器内暴露归档凭据给具备 `bypass permissions` 的 AI Agent。
- **经由 JoyMaaS 服务端中转文件内容**：会放大网关带宽与内存压力。
- **控制侧增量拉取 + 服务端签发短时效 PUT 预签名 URL 直传对象存储（采纳）**：凭据绝不进入客机沙箱、无需在客机网络策略开洞、本地与 SSH 云端模式共用同一套代码，且对象存储主密钥不出 JoyMaaS。

> 当前 Cage-Joey 有“允许直连内网”设置，默认允许 127/8、RFC1918 IPv4 TCP 通过宿主机网络直连；该设置不改变本 ADR 的凭据边界，宿主机服务仍须认证访问者。

## Consequences

- 客机内无需预装额外同步二进制（控制侧通过内嵌只读 Python 探针流式读取，并跳过软链、限制单文件大小，结合 30 秒静默防抖与 `size + mtime + sha256` 增量去重）。
- `.jsonl` 的 `created_date` 优先取首条有效 JSON `timestamp`（按 `Asia/Shanghai` 折算），避免因文件拷贝或容器重启导致日期漂移；其余文件（如 `memory/`）回退到文件时间戳。
- 同步能力同时保留独立 CLI（`cmd/cage-session-sync`）与 `cage session-sync` 子命令，便于运维排查或独立调度。
- 相关实现见本仓库提交 `15c3af1` 及 `joy-maas` 提交 `d930f32`。
