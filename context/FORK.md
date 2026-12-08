# Cage-Joey 分叉维护指南

本仓库是上游 `Lee-xeo/Claude-Cage` 的分叉（见 [ADR-0001](adr/0001-fork-main-as-cage-joey.md)）。为了能持续 rebase 上游，所有分叉改动都遵守下面的隔离规则（决策见 [ADR-0005](adr/0005-isolate-fork-code-behind-thin-seams.md)）。

## 规则

1. **新功能写在分叉自己的文件里**，不要写进上游已有的文件。
2. **上游文件只留"接缝"（seam）**：一行 import、一个函数调用、一个字段，把逻辑委托给分叉文件。
3. **能在模块边界拦截的，就用 patch/装饰模块**；改动落在上游函数或 JSX 中间时，才留一行 hook 调用。
4. **不要复制上游模块再改**。复制后上游对原文件的修复不会产生冲突，会被悄悄漏掉，这比冲突更危险。
5. 每处接缝都登记在 [`scripts/joey/seams.txt`](../scripts/joey/seams.txt)，并写明为什么不能放进分叉文件。`scripts/joey/check-seams.sh` 会在 CI（`.github/workflows/joey.yml`）里检查：改了未登记的上游文件就失败。

## 分叉文件放在哪里

| 区域 | 分叉文件 | 上游文件里的接缝 |
|---|---|---|
| Go 各包 | 同包下的 `joey_hooks.go`（接缝实现）与功能文件（`session_sync.go`、`joymaas_*.go`、`internal/sessionsync/`…） | 一行调用，如 `s.registerJoeyRoutes(mux)`、`normalizeJoeyProfile(&p)`、`runJoeyCommand(args, path)` |
| Go 结构体字段 | 在结构体末尾单独成块（空行 + 注释），或内嵌 `joeyServerState` | 避免 gofmt 重新对齐整个结构体 |
| 前端 | `ui/src/joey/`（组件、hook、样式、测试） | 一行 import + 一个 hook 调用或一个元素 |
| 界面词条 | `ui/src/joey/locales/<lang>.json`，只放分叉新增的 key | `interface-language.mjs` 在运行时合并；上游词条测试跳过 `ui/src/joey/` |
| 云端构建脚本 | `deploy/cloud/joey-build-guest.sh`（由 `build-guest.sh` source） | `source` 一行 + `cage_stage_emit` 检查点 |
| 原生更新器 | `desktop/JoeyUpdates.swift`（`-D CAGE_JOEY`）、`desktop/windows/JoeyUpdates.cs` + `Directory.Build.targets` | 签名校验函数开头一行，编译清单加文件 |
| 更新服务器与落地页 | `deploy/joey-cage-site/` | 无 |
| 版本号 | `scripts/joey/VERSION_SUFFIX`、`scripts/joey/with-joey-version.mjs` | 无（打包时临时改写，结束后还原） |
| 打包技能 | `.agents/skills/cage-joey-packaging/` | 无 |
| 文档 | `deploy/cloud/BUILD-HTTPS-PROXY.md`、`context/` | `docs/guide/cloud.md` 一处链接 |
| CI | `.github/workflows/joey.yml` | 无 |

`deploy/cloud/lifecycle.sh` 是例外：它以单个字符串嵌入 Go 二进制并经 SSH 执行，远端无法 source 其他文件，所以检查点和代理参数只能直接写在里面。

## 同步上游

```sh
git remote add upstream https://github.com/Lee-xeo/Claude-Cage.git   # 首次
git fetch upstream
git rebase upstream/main            # 冲突应只出现在 seams.txt 列出的文件里
git rev-parse upstream/main > scripts/joey/UPSTREAM_BASE
bash scripts/joey/check-seams.sh    # 核对接缝清单；不再修改的文件会提示删除
```

rebase 后再跑一遍：

- `cd ui && npm test && npm run lint`：`ui/src/joey/locales.test.mjs` 会提示上游已经翻译、需要从分叉词条里删掉的重复 key。
- `python3 -I deploy/cloud/cloud-build-proxy.test.py`
- macOS：`bash scripts/test-app-updates.sh`（上游更新测试）与 `bash scripts/joey/test-joey-updates.sh`（Cage-Joey 更新渠道）
- `node --test deploy/joey-cage-site/scripts/*.test.mjs`
- Go：`CGO_ENABLED=1 go test -tags "$TAGS" ./internal/remotehost ./internal/appupdate/... ./internal/sessionsync ./internal/workbench ./cmd/cage ./cmd/cage-session-sync`（`TAGS` 见 `Makefile`）

## 发布新版本

见 [deploy/joey-cage-site/README.md](../deploy/joey-cage-site/README.md)：`VERSION_SUFFIX` 加一并提交 → 打包技能 `release` → `make -C deploy/joey-cage-site docker-allx deploy`。跟进上游新版本后，后缀从 `joey.1` 重新开始。

`build-guest.sh` 里 v0.2.5 单元改名的修复（`audio-output`、`services` 等）是上游缺陷的补丁；上游修好后 rebase 时直接采用上游版本即可。
