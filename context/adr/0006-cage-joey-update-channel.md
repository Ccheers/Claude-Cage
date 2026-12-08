---
status: accepted
date: 2026-12-08
---

# 自建 Cage-Joey 更新渠道：签名清单 + SHA-256，替代代码签名

Cage-Joey 之前切断了上游更新（避免装回上游版本），用户只能手动下载覆盖安装。我们决定在 `joey-cage.123u.com` 自建更新服务器（`deploy/joey-cage-site`），并复用上游的整套更新机制（检查、断点续传、原生安装器的替换与回滚）。

上游的原生更新器只接受与当前应用同一 Apple Team ID / Authenticode 证书签名的安装包，而 Cage-Joey 没有代码签名证书。我们的替代方案：

- 发布清单 `releases.json` 用 ed25519 私钥签名，公钥编译进应用（`internal/appupdate/joey_channel.go`）。只有验签通过的清单才会被使用，清单里记录每个安装包的 SHA-256。
- Go 端下载后核对 SHA-256；原生更新器在 `-D CAGE_JOEY` / `CAGE_JOEY` 编译开关下，把发布者校验换成固定的 Cage-Joey 身份加应用身份、版本、架构检查（`desktop/JoeyUpdates.swift`、`desktop/windows/JoeyUpdates.cs`），并跳过 Gatekeeper 评估。安装器执行前会再次核对 SHA-256。
- 应用自己下载的文件不带隔离标记，覆盖安装后 macOS 不会再弹 Gatekeeper；Windows 覆盖安装也不需要重新信任。

版本号为「上游版本-joey.N」，后缀在 `scripts/joey/VERSION_SUFFIX`，打包时临时写入版本文件，不改上游的 `VERSION`。

## Considered Options

- **只做半自动（提示后打开下载页）**：不碰原生更新器，但每次都要用户手动替换应用。
- **申请 Apple Developer ID 与 Windows 证书**：最规范，但目前没有证书，且需要公证流水线。以后有了证书，可以去掉 `CAGE_JOEY` 开关，把发布者校验固定到我们的 Team ID 和证书。
- **只靠 HTTPS 与清单里的 SHA-256**：拿到服务器或镜像仓库权限的人就能给所有客户端推送代码。清单签名把信任根放到一把离线保存的私钥上。

## Consequences

- 发布私钥一旦丢失，已安装的客户端无法再验证任何更新，需要人人手动重装。私钥必须离线备份。
- 没有 Apple 签名，更新后 macOS 钥匙串可能对已保存的凭据询问一次访问授权。
- 镜像里只放一个版本，回滚靠部署旧镜像 tag；客户端只升级、不降级。
- 上游测试仍覆盖共享的更新机制：测试通过 `appupdate.UseUpstreamChannelForTests` 切回 GitHub 渠道。Swift 和 C# 的上游测试在不带开关的情况下编译。
- `0.2.5-joey.1` 之前的开发包没有更新渠道，需要手动安装一次。
