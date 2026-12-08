---
status: accepted
date: 2026-12-07
---

# 分叉代码放进独立文件，上游文件只留薄接缝

Cage-Joey 需要持续 rebase 上游 `Claude-Cage`。最初的分叉改动直接写进上游文件（`server.go`、`account.jsx`、14 个词条文件、`build-guest.sh` 等），涉及 44 个上游文件、约 1900 行；其中词条文件的末尾追加，在上游每次新增词条时都必然冲突。

我们决定：分叉逻辑全部放进分叉自有的文件（Go 的 `joey_hooks.go` 与功能文件、`ui/src/joey/`、`deploy/cloud/joey-*.sh`），上游文件只保留一行 import、调用或字段。所有接缝登记在 `scripts/joey/seams.txt`，由 `scripts/joey/check-seams.sh` 在 CI 中检查。重构后，被修改的上游文件只剩 28 个、约 160 行（不含 `go.work.sum`）。

## Considered Options

- **在上游文件中直接修改（原状）**：冲突面大，且难以分辨哪些行属于分叉。
- **复制上游模块为 patch 版本，引用改指向它**：复制件不会与上游修复产生冲突，上游的修复会被悄悄漏掉；所有引用点也都成为新的上游改动。只在能整体装饰、不需要复制的模块边界上使用。
- **独立文件 + 薄接缝 + 清单检查（采纳）**：冲突只发生在登记过的接缝行，并且一眼就能看出该怎么解决。

## Consequences

- 分叉词条在运行时合并到上游词条之上；上游以后翻译了同一个 key 时，`ui/src/joey/locales.test.mjs` 会失败，提示从分叉词条里删除。
- `deploy/cloud/lifecycle.sh` 以单个字符串嵌入二进制并经 SSH 执行，无法拆出文件，仍是较大的接缝。
- 每次 rebase 后需要更新 `scripts/joey/UPSTREAM_BASE`。维护流程见 [context/FORK.md](../FORK.md)。
