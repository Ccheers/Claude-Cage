---
status: accepted
date: 2026-12-04
---

# 以独立分叉 `main` 维护 `Cage-Joey.app`

我们决定直接在 fork 仓库的 `main` 分支演进并产出独立命名的 `Cage-Joey.app`，而不是把企业定制能力拆成临时补丁或等待上游合入。原因是我们需要强制 JoyMaaS OAuth 登录门禁、默认静默会话归档和企业内网部署适配，这些需求与上游个人桌面版定位存在根本分歧，已形成实质分叉。

## Considered Options

- **仅维持上游贡献分支**：无法承载强制登录门禁、隐藏配置和企业默认端点，且每次上游发布都需人工重打补丁。
- **在 fork `main` 独立维护并命名为 `Cage-Joey.app`（采纳）**：与原版 `Cage.app` 可同机共存，同时保留与上游按需同步的基础结构。

## Consequences

- `HostProfile` 新增了 `build_https_proxy` 等字段，而原版 Cage 读取 `remote-hosts.json` 启用了 `DisallowUnknownFields`；一旦某主机保存了扩展字段，原版 `Cage.app` 无法直接读取同一份文件，需与原版区分使用。
- 同步跟进上游 `v0.2.5` 时需关注其客机脚本重命名遗漏（例如 `351e62d` 修复的 `build-guest.sh` 与 `56d170c` 修复的 `claude-account.py`）。
