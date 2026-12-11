---
name: cage-joey-packaging
display_name: Cage-Joey 打包
description: 在 macOS 上为 Ccheers/Claude-Cage（Cage-Joey）这个 fork 打 macOS dmg 或 Windows setup 安装包、以及发布到 joey-cage.123u.com 更新服务器时用；用户说「打个 mac 包」「windows 也打个包」「重新打包」「出个安装包」「发个新版」「推送更新」都走它。只处理本机仓库 /Users/eric/GoProject/claude-cage-build-proxy，不负责上游正式签名与公证发行。
---

# Cage-Joey 打包（macOS + Windows）

这个技能把当前工作区构建成可交付的安装包：macOS 是装着 `Cage-Joey.app` 的 dmg，Windows 是 NSIS 的 unsigned setup。两个平台都从 macOS 主机完成；Windows 的 QEMU 运行时复用已有的 Windows 构建产物。同一套安装包既用于首装，也经 `deploy/joey-cage-site` 的更新服务器推给已安装的客户端自动更新（见 `context/adr/0006-cage-joey-update-channel.md`）。

## 什么时候用 / 不用它

- 用：在这个 fork 里说「打个 mac 包」「windows 也打个包」「重新打包」「出个安装包」「按当前改动打包」。
- 不用：上游 `Lee-xeo/Claude-Cage` 的正式签名 / 公证发布；只改代码不打包；需要 Developer ID、notarization 或 Windows 真机验收的发行流程。
- 用户没指定平台时问一句，默认按最近一次问过的平台，其次先 mac 后 windows。

## 输入与前提

- 仓库默认 `/Users/eric/GoProject/claude-cage-build-proxy`，可用 `--repo` 或 `CAGE_REPO` 指定。
- 版本号 = 上游 `VERSION` + `-` + `scripts/joey/VERSION_SUFFIX`（例如 `0.2.5-joey.1`）。脚本构建时临时写入版本文件、结束后还原，不要手改 `VERSION`。**要发新版先把 `VERSION_SUFFIX` 加一**（`joey.1` → `joey.2`）；跟进上游新版本后从 `joey.1` 重新开始。已发布的版本号不能复用，客户端只升级到更高版本。
- 产物始终包含**当前工作区**（含未提交改动）；报告里写清 HEAD 提交与是否 dirty。发布到更新服务器的包应来自已提交的代码。
- 产物在 `_output/releases/<version>/`：`Cage-<version>-macos-arm64.dmg`、`Cage-<version>-windows-amd64-setup.exe`。自动更新只发 Apple 芯片 mac 包。
- 不自动替换 `/Applications` 或 Windows 已安装版本。用户明确要求「装上」时才用 `scripts/build-app.sh --install`，并先让用户退出正在运行的应用。

## 快速路径（脚本）

本技能目录下的脚本把构建、校验、打包串起来：

```bash
bash .agents/skills/cage-joey-packaging/scripts/package-cage-joey.sh mac --repo /Users/eric/GoProject/claude-cage-build-proxy
bash .agents/skills/cage-joey-packaging/scripts/package-cage-joey.sh windows --repo /Users/eric/GoProject/claude-cage-build-proxy
# 发新版：两个平台打包 + 签名暂存，然后推镜像并部署（部署前先和用户确认）
bash .agents/skills/cage-joey-packaging/scripts/package-cage-joey.sh release --repo /Users/eric/GoProject/claude-cage-build-proxy
make -C deploy/joey-cage-site docker-allx deploy
```

`stage` 需要发布签名私钥 `~/.config/cage-joey/release-ed25519.pem`（或 `CAGE_JOEY_RELEASE_KEY`）。私钥缺失时停下报告，**不要重新生成**：新密钥签的清单会被所有已安装客户端拒绝。推镜像和 Helm 部署会影响所有用户，执行前要得到用户明确同意。

脚本失败就停下，把失败的命令与错误原文报给用户；不要绕过校验继续打包。成功时脚本会打印产物路径、大小和 SHA256。

这个技能随仓库版本化管理；如果当前运行时的技能根没有包含项目目录，先读本文件再按步骤执行。

## macOS 流程

1. 运行 `CAGE_APP_NAME=Cage-Joey bash scripts/build-app.sh`。它会重建 UI、Go 后端、Swift 壳、代理核心和云部署包，并做 ad-hoc 签名。
2. 校验：`codesign --verify --deep --strict _output/Cage-Joey.app`、`lipo -archs`、`Info.plist` 的 `CFBundleName` / `CageVersion`，以及 App 内 `cage verify-web-assets`、`cage verify-vm-assets`。
3. 把应用以 `Cage-Joey.app` 之名连同 `/Applications` 快捷方式放进 dmg（`hdiutil create -format UDZO`）。更新器挂载 dmg 后只认根目录的 `Cage-Joey.app`。
4. 只读挂载 dmg，再验一次签名和 `CageVersion`。

产物在 `_output/Cage-Joey.app` 和 `_output/releases/<version>/Cage-<version>-macos-arm64.dmg`。

## Windows 流程（macOS 交叉构建）

QEMU 必须在 Windows 上编译，macOS 只做交叉构建与打包。开始前先确认：

- `_output/ci-windows/stage/Cage` 存在，且 `version.txt` 等于 `VERSION`。
- stage 的 `resources/runtime/qemu/cage-build.json` 里的 `source` 等于 `packaging/windows/dependencies.json` 的 `qemuSource` 去前缀后的 SHA。QEMU 源码或 `patches/qemu` 变了就**不能**复用旧运行时，应停下去 Windows 机器 / CI 重建。
- `dotnet --version` 等于 `global.json` 的 SDK；`pwsh`、`makensis`、`7z`、`go`、`node`、`npm` 都在 PATH。

### 没有 stage 时：从已发布的 Windows 安装包恢复

打包机上可能只有一份旧的 `_output`，甚至完全没有 stage。只要站点上已经有一个用**同一份 QEMU 源码**构建的 Windows 安装包，就可以从它恢复，不需要在 Mac 上编译 QEMU：

```bash
bash .agents/skills/cage-joey-packaging/scripts/restore-windows-stage.sh \
  --repo /Users/eric/GoProject/claude-cage-build-proxy
```

脚本会从 `https://joey-cage.123u.com/releases/releases.json` 选择最新发布（可用 `--release v0.2.5-joey.6` 指定），并用 `internal/appupdate/joey_channel.go` 里的公钥校验清单签名。随后它校验安装包 SHA-256、内嵌 `dependencies.json`、QEMU `source` 和 `cage-build.json` 中每个运行时文件的哈希，再恢复 `resources/runtime/qemu`、`openssh`、`conpty`、WebView2、mihomo、许可证和 `version.txt`。已有 stage 只有加 `--force` 才会替换，旧目录会改名为 `Cage.previous-<时间>` 保留。

`--archive FILE` 可复用已经下载的安装包，但仍会从发布清单取得并校验摘要。发布清单里的 Windows 包与当前 `dependencies.json` 或 QEMU source 不一致时，脚本会失败；这时只能在 Windows CI / Windows 机器上重建，不能在 Mac 上改哈希绕过。

然后脚本按顺序执行：

1. `npm --prefix ui run build`，把前端产物写进 `internal/workbench/web`。
2. `make assets GOARCH=amd64`，生成 Windows 客机需要的 Linux x86_64 guestagent。
3. 交叉编译 `resources/cage.exe`（`CGO_ENABLED=0 GOOS=windows GOARCH=amd64`，带 `external_hcs,external_wsl2,yq_*` 标签）。
4. `dotnet publish desktop/windows/Cage.Windows.csproj -c Release -r win-x64 --self-contained true -p:EnableWindowsTargeting=true ...` 生成 `Cage.exe`。
5. 从 stage 复制 QEMU / OpenSSH / ConPTY / WebView2 / mihomo，重建云部署包和许可证；写 `Cage.install-id`、`version.txt`、`DEVELOPMENT-BUILD.txt`。
6. `pwsh -NoProfile -File scripts/package-windows.ps1 -SkipBuild` 生成 NSIS 安装包与 `SHA256SUMS`。
7. 解包安装器，与 `_output/windows-amd64/app` 逐文件比对哈希；`Cage.install-files.json` 内部哈希必须零错误；安装包不得超过 512 MiB（自动更新上限）。

## 验证清单

- mac：签名通过、架构正确、版本等于 Cage-Joey 版本号、两份 assets 校验通过、dmg 挂载后签名与版本仍正确。
- win：`Cage.exe` ProductVersion 为 `VERSION`、manifest 零错误、安装器解包后的每个文件与构建目录一致、`SHA256SUMS` 已更新、大小小于 512 MiB。
- 报告产物绝对路径、字节数、SHA256，以及本次源码的 HEAD 提交和 dirty 状态。

## 边界

- 不做 Apple / Authenticode 签名与公证。完整性靠 ed25519 签名的发布清单与 SHA-256（`stage` 时签名）。
- 推镜像、Helm 部署会把新版推给所有已安装客户端，只在用户明确要求时执行。
- macOS 包是 ad-hoc 签名，首次打开需在「隐私与安全性」中放行；Windows 包是 unsigned，SmartScreen 可能拦截。两者之后都能在应用内自动更新。
- macOS 上无法运行 Windows 工作台、QEMU 或安装器；**不要声称 Windows 安装/启动已验证**，只能说明结构校验通过。
- 不覆盖用户正在使用的安装；不把 `CageData` 或已安装目录打进包。
- 仓库脚本与本技能冲突时以仓库脚本为准，并回报差异。

## 常见失败

- 缺 QEMU stage / stage 版本过期 / QEMU source 不匹配：先运行 `restore-windows-stage.sh`，从签名发布清单恢复同源码运行时；没有兼容的已发布 Windows 包时，停下并说明需要先跑 Windows CI 或 Windows 构建。
- `.NET SDK` 版本不符：安装 `global.json` 锁定的版本后重试，不要改 `global.json`。
- `makensis` 缺失：`scripts/install-nsis.ps1` 安装后把 `nsis-<version>` 加进 PATH。
- Go / Node / uv / 7-Zip 缺失或工具链下载失败：按仓库 `docs/windows.md` 的对应段落处理，保留原始报错。
