#!/usr/bin/env bash
# Build and package Cage-Joey for macOS and Windows from a macOS host.
set -euo pipefail

usage() {
  cat <<'EOF'
用法：package-cage-joey.sh <mac|windows|all|stage|release> [--repo PATH]

  mac      构建 Cage-Joey.app，校验后打成 dmg（首装与自动更新共用）
  windows  在 macOS 上交叉构建 Windows 应用，复用 Windows QEMU 运行时并生成 NSIS 安装包
  all      先 mac 后 windows
  stage    把本版本的 dmg 与 setup.exe 签名暂存到 deploy/joey-cage-site/releases/
  release  all + stage；之后用 make -C deploy/joey-cage-site docker-allx deploy 上线

版本号为「上游 VERSION-scripts/joey/VERSION_SUFFIX」，例如 0.2.5-joey.1；
构建期间临时写入版本文件，结束后还原（scripts/joey/with-joey-version.mjs）。
发新版前先把 VERSION_SUFFIX 加一，已发布的版本号不能复用。

环境变量：
  CAGE_REPO       仓库根目录（默认当前目录）
  CAGE_APP_NAME   macOS 应用名（默认 Cage-Joey）
EOF
}

die() {
  printf '错误：%s\n' "$*" >&2
  exit 1
}

[[ $# -ge 1 ]] || { usage >&2; exit 2; }
action=$1
shift
case "$action" in
  mac|windows|all|stage|release) ;;
  -h|--help) usage; exit 0 ;;
  *) usage >&2; exit 2 ;;
esac

script_path=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/$(basename "${BASH_SOURCE[0]}")
repo=${CAGE_REPO:-$PWD}
while [[ $# -gt 0 ]]; do
  case "$1" in
    --repo)
      [[ $# -ge 2 ]] || die '--repo 缺少路径'
      repo=$2
      shift 2
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    *) die "未知参数：$1" ;;
  esac
done

repo=$(cd "$repo" && pwd)
[[ -f "$repo/VERSION" && -f "$repo/scripts/build-app.sh" ]] ||
  die "$repo 不是 Cage 仓库（缺 VERSION 或 scripts/build-app.sh）"
cd "$repo"

# Builds run with the Cage-Joey version applied to the version files.
if [[ -z "${CAGE_JOEY_VERSION:-}" && "$action" != stage ]]; then
  exec node scripts/joey/with-joey-version.mjs -- bash "$script_path" "$action" --repo "$repo"
fi
version=${CAGE_JOEY_VERSION:-$(node scripts/joey/with-joey-version.mjs --print)}
upstream_version=${CAGE_UPSTREAM_VERSION:-$(tr -d '\r\n' < VERSION)}
[[ "$version" =~ -joey\.[0-9]+$ ]] || die "Cage-Joey 版本号无效：$version"
release_dir="_output/releases/$version"
mac_dmg="$release_dir/Cage-$version-macos-arm64.dmg"
windows_setup="$release_dir/Cage-$version-windows-amd64-setup.exe"
app_name=${CAGE_APP_NAME:-Cage-Joey}
host_arch=$(uname -m)
case "$host_arch" in
  arm64) mac_arch=arm64 ;;
  x86_64) mac_arch=amd64 ;;
  *) die "不支持的 macOS 架构：$host_arch" ;;
esac

cleanup_dirs=()
cleanup() {
  local dir
  for dir in ${cleanup_dirs[@]+"${cleanup_dirs[@]}"}; do
    [[ -n "$dir" ]] && rm -rf "$dir"
  done
}
trap cleanup EXIT

package_mac() {
  [[ $(uname -s) == Darwin ]] || die 'macOS 包只能在 macOS 上构建'
  printf '==> 构建 macOS App（%s %s）\n' "$app_name" "$version"
  CAGE_APP_NAME="$app_name" bash scripts/build-app.sh

  local app="_output/$app_name.app"
  [[ -d "$app" ]] || die "构建结束但找不到 $app"
  codesign --verify --deep --strict --verbose=2 "$app"
  local arch
  arch=$(lipo -archs "$app/Contents/MacOS/Cage")
  local actual
  actual=$(/usr/libexec/PlistBuddy -c 'Print :CageVersion' "$app/Contents/Info.plist")
  [[ "$actual" == "$version" ]] || die "App 版本 $actual 与 VERSION $version 不一致"
  "$app/Contents/Resources/cage" verify-web-assets
  "$app/Contents/Resources/cage" verify-vm-assets

  [[ "$mac_arch" == arm64 ]] || die '自动更新只发布 Apple 芯片包；请在 Apple 芯片 Mac 上打包'
  printf '==> 生成 dmg\n'
  mkdir -p "$release_dir"
  local image_root
  image_root=$(mktemp -d "${TMPDIR:-/tmp}/cage-joey-dmg.XXXXXX")
  cleanup_dirs+=("$image_root")
  # The updater mounts the image and looks for Cage-Joey.app at its root
  # (desktop/JoeyUpdates.swift imageAppName).
  ditto "$app" "$image_root/Cage-Joey.app"
  ln -s /Applications "$image_root/Applications"
  rm -f "$mac_dmg"
  hdiutil create -quiet -volname "Cage-Joey $version" -srcfolder "$image_root" -format UDZO -ov "$mac_dmg"

  printf '==> 校验 dmg\n'
  local mount
  mount=$(mktemp -d "${TMPDIR:-/tmp}/cage-joey-mount.XXXXXX")
  cleanup_dirs+=("$mount")
  hdiutil attach -quiet -readonly -nobrowse -noautoopen -mountpoint "$mount" "$mac_dmg"
  local mounted_version
  mounted_version=$(/usr/libexec/PlistBuddy -c 'Print :CageVersion' "$mount/Cage-Joey.app/Contents/Info.plist" || true)
  codesign --verify --deep --strict "$mount/Cage-Joey.app" || { hdiutil detach -quiet "$mount"; die 'dmg 内应用签名校验失败'; }
  hdiutil detach -quiet "$mount"
  [[ "$mounted_version" == "$version" ]] || die "dmg 内应用版本 $mounted_version 与 $version 不一致"

  local sha bytes
  sha=$(shasum -a 256 "$mac_dmg" | awk '{print $1}')
  bytes=$(stat -f%z "$mac_dmg")
  printf '\nmacOS 包：%s\n大小：%s bytes\nSHA256：%s\n' "$repo/$mac_dmg" "$bytes" "$sha"
  printf '注意：ad-hoc 签名，未公证；拷到其他 Mac 可能需要右键打开。\n'
}

package_windows() {
  [[ $(uname -s) == Darwin ]] || die 'Windows 交叉构建目前只在 macOS 上验证过'
  local stage="_output/ci-windows/stage/Cage"
  local app="_output/windows-amd64/app"
  local sdk expected

  [[ -d "$stage" ]] ||
    die "缺少 $stage。先在 Windows CI / Windows 机器上构建一次，或把失败的 Windows 候选目录放回该位置。"
  # The stage only donates the QEMU runtime; it is built for the upstream version.
  [[ $(tr -d '\r\n' < "$stage/version.txt") == "$upstream_version" ]] ||
    die "$stage/version.txt 与上游 VERSION $upstream_version 不一致；请先重建 Windows 候选。"

  local stage_source dep_file dep_source
  stage_source=$(node -e '
    const fs = require("fs");
    const p = process.argv[1];
    const b = JSON.parse(fs.readFileSync(p, "utf8"));
    process.stdout.write(b.source || "");
  ' "$stage/resources/runtime/qemu/cage-build.json")
  dep_file=$(node -e '
    const d = require("./packaging/windows/dependencies.json");
    process.stdout.write(d.qemuSource.file);
  ')
  dep_source=${dep_file#qemu-}
  dep_source=${dep_source%-source.tar}
  [[ "$stage_source" == "$dep_source" ]] ||
    die "QEMU 运行时来自 $stage_source，但 dependencies.json 固定 $dep_source；QEMU 源码/补丁变了，必须在 Windows 上重编 QEMU。"

  sdk=$(node -e 'process.stdout.write(require("./global.json").sdk.version)')
  expected=$(dotnet --version)
  [[ "$expected" == "$sdk" ]] ||
    die ".NET SDK 是 $expected，global.json 要求 $sdk；安装对应 SDK 后重试。"
  local tool
  for tool in pwsh makensis 7z go node npm; do
    command -v "$tool" >/dev/null || die "缺少命令：$tool"
  done
  [[ ! -e "$app/CageData" ]] || die "$app 含用户数据 CageData；换一个干净的构建目录。"

  printf '==> 构建前端\n'
  npm --prefix ui ci --no-audit --no-fund
  npm --prefix ui run build

  printf '==> 生成 Linux x86_64 客机资源\n'
  make assets GOARCH=amd64

  printf '==> 交叉编译 Windows cage.exe\n'
  mkdir -p "$app/resources"
  local lima_version
  lima_version=$(cat internal/limaembed/lima-version)
  CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath \
    -tags external_hcs,external_wsl2,yq_noxml,yq_nolua,yq_noini,yq_nohcl,yq_notoml,yq_noprops,yq_nocsv,yq_nouri,yq_nobase64,yq_nosh,yq_noshell \
    -ldflags "-s -w -X github.com/Lee-xeo/Claude-Cage/internal/version.Version=$version -X github.com/lima-vm/lima/v2/pkg/version.Version=$lima_version" \
    -o "$app/resources/cage.exe" ./cmd/cage

  printf '==> 发布 Windows 桌面程序\n'
  DOTNET_CLI_TELEMETRY_OPTOUT=1 DOTNET_NOLOGO=1 \
    dotnet publish desktop/windows/Cage.Windows.csproj -c Release -r win-x64 --self-contained true \
      -p:EnableWindowsTargeting=true -p:PublishSingleFile=true -p:RestoreLockedMode=true \
      -p:Version="$version" -p:InformationalVersion="$version" -o "$app"

  printf '==> 装配运行时与许可证\n'
  rm -rf "$app/resources/runtime" "$app/resources/licenses"
  mkdir -p "$app/resources/runtime"
  cp -R "$stage/resources/runtime/qemu" "$stage/resources/runtime/openssh" "$stage/resources/runtime/conpty" "$app/resources/runtime/"
  cp "$stage/resources/runtime/MicrosoftEdgeWebView2RuntimeInstallerX64.exe" "$app/resources/runtime/"
  cp "$stage/resources/mihomo.exe" "$app/resources/"
  cp "$stage/resources/dependencies.json" "$app/resources/"
  cp -R "$stage/resources/licenses" "$app/resources/"
  cp packaging/windows/README.txt "$app/README.txt"
  cp LICENSE "$app/LICENSE.txt"
  printf '%s' 'io.github.lee-xeo.claude-cage' > "$app/Cage.install-id"
  printf '%s' "$version" > "$app/version.txt"
  printf 'Unsigned Cage-Joey build. Updates install from https://joey-cage.123u.com, verified by the signed release manifest. Windows 10/11 runtime acceptance is still required.\n' > "$app/DEVELOPMENT-BUILD.txt"
  rm -f "$app"/*.pdb "$app"/*.xml
  node scripts/collect-app-licenses.mjs "$app/resources/licenses"
  node scripts/bundle-cloud-kit.mjs "$app/resources"

  printf '==> 生成 NSIS 安装包\n'
  pwsh -NoProfile -File scripts/package-windows.ps1 -SkipBuild

  local out="_output/releases/$version/windows/Cage-$version-windows-amd64-setup-unsigned.exe"
  [[ -f "$out" ]] || die "找不到安装包：$out"
  local bytes
  bytes=$(stat -f%z "$out")
  (( bytes <= 512 * 1024 * 1024 )) || die "安装包 $bytes bytes 超过 512 MiB 更新上限"

  printf '==> 校验安装器内容\n'
  local check top
  check=$(mktemp -d "${TMPDIR:-/tmp}/cage-joey-package.XXXXXX")
  cleanup_dirs+=("$check")
  7z x -y -o"$check" "$out" >/dev/null
  top=$(find "$check" -mindepth 1 -maxdepth 1 -type d -print -quit)
  [[ -n "$top" ]] || die '安装器解包后没有顶层目录'

  (cd "$app" && find . -type f ! -name 'Cage.install-files.json' -print0 |
    sort -z | xargs -0 shasum -a 256 | sed 's#  \./#  #') > "$check/app.sums"
  (cd "$top" && find . -type f ! -name 'Cage.install-files.json' -print0 |
    sort -z | xargs -0 shasum -a 256 | sed 's#  \./#  #') > "$check/inst.sums"
  diff -q "$check/app.sums" "$check/inst.sums" >/dev/null ||
    die '安装器解包内容与构建目录不一致'

  node -e '
    const fs = require("fs"), path = require("path"), crypto = require("crypto");
    const app = process.argv[1];
    const m = JSON.parse(fs.readFileSync(path.join(app, "Cage.install-files.json"), "utf8"));
    const bad = [];
    for (const e of m.files) {
      const h = crypto.createHash("sha256").update(fs.readFileSync(path.join(app, e.path))).digest("hex");
      if (h !== e.sha256) bad.push(e.path);
    }
    if (bad.length) { console.error("manifest mismatch:", bad.slice(0, 5)); process.exit(1); }
    console.log("manifest ok:", m.files.length);
  ' "$app"

  mkdir -p "$release_dir"
  cp "$out" "$windows_setup"
  local sha
  sha=$(shasum -a 256 "$windows_setup" | awk '{print $1}')
  printf '\nWindows 安装包：%s\n大小：%s bytes\nSHA256：%s\n' "$repo/$windows_setup" "$bytes" "$sha"
  printf '注意：unsigned 开发包；macOS 上无法验证 Windows 安装与启动。\n'
}

stage_release() {
  local args=(--version "$version")
  [[ -f "$mac_dmg" ]] && args+=(--mac "$mac_dmg")
  [[ -f "$windows_setup" ]] && args+=(--windows "$windows_setup")
  (( ${#args[@]} > 2 )) || die "找不到 $version 的安装包，先运行 mac / windows"
  [[ -f "$mac_dmg" && -f "$windows_setup" ]] || printf '注意：只暂存了一个平台，另一个平台在本版本不可更新。\n'
  printf '==> 签名并暂存发布版本 %s\n' "$version"
  node deploy/joey-cage-site/scripts/stage-release.mjs "${args[@]}"
  printf '\n下一步：make -C deploy/joey-cage-site docker-allx deploy\n'
}

case "$action" in
  mac) package_mac ;;
  windows) package_windows ;;
  all)
    package_mac
    package_windows
    ;;
  stage) stage_release ;;
  release)
    package_mac
    package_windows
    stage_release
    ;;
esac
