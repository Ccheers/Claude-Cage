#!/usr/bin/env bash
# Restore _output/ci-windows/stage/Cage from a published, signed Cage-Joey
# Windows installer. QEMU itself is never built on macOS.
set -euo pipefail

usage() {
  cat <<'EOF'
用法：restore-windows-stage.sh [--repo PATH] [--release latest|vX.Y.Z-joey.N]
                              [--archive FILE] [--output PATH] [--force]

从 joey-cage.123u.com 的签名发布清单恢复 Windows QEMU stage：
  - 校验 releases.json 的 ed25519 签名；
  - 校验 Windows 安装包的 SHA-256；
  - 要求内嵌 dependencies.json 与仓库一致；
  - 要求 QEMU source 等于 dependencies.json 的 qemuSource.commit；
  - 校验 cage-build.json 里的全部运行时文件哈希；
  - 写出 _output/ci-windows/stage/Cage（默认）。

--archive 用于复用已下载的安装包，但仍从发布清单取得并校验其摘要。
--force 会把已有 stage 改名保留为 Cage.previous-<时间>，不会直接删除。
EOF
}

die() {
  printf '错误：%s\n' "$*" >&2
  exit 1
}

repo=${CAGE_REPO:-$PWD}
release=latest
archive=
output=
force=0
while [[ $# -gt 0 ]]; do
  case "$1" in
    --repo) [[ $# -ge 2 ]] || die '--repo 缺少路径'; repo=$2; shift 2 ;;
    --release) [[ $# -ge 2 ]] || die '--release 缺少版本'; release=$2; shift 2 ;;
    --archive) [[ $# -ge 2 ]] || die '--archive 缺少文件'; archive=$2; shift 2 ;;
    --output) [[ $# -ge 2 ]] || die '--output 缺少路径'; output=$2; shift 2 ;;
    --force) force=1; shift ;;
    -h|--help) usage; exit 0 ;;
    *) die "未知参数：$1" ;;
  esac
done

repo=$(cd "$repo" && pwd)
[[ -f "$repo/VERSION" && -f "$repo/packaging/windows/dependencies.json" ]] ||
  die "$repo 不是 Cage 仓库"
[[ $(uname -s) == Darwin ]] || die '这个恢复流程目前只在 macOS 打包机上使用'
for tool in curl node 7z; do
  command -v "$tool" >/dev/null || die "缺少命令：$tool"
done

[[ -n "$output" ]] || output="$repo/_output/ci-windows/stage/Cage"
output=$(cd "$(dirname "$output")" 2>/dev/null && pwd)/$(basename "$output") || {
  mkdir -p "$(dirname "$output")"
  output=$(cd "$(dirname "$output")" && pwd)/$(basename "$output")
}
if [[ -e "$output" && $force -ne 1 ]]; then
  die "stage 已存在：${output}（确认要替换时加 --force；旧目录会改名保留）"
fi

if [[ -n "$archive" ]]; then
  archive=$(cd "$(dirname "$archive")" && pwd)/$(basename "$archive")
  [[ -f "$archive" ]] || die "找不到安装包：$archive"
fi

mkdir -p "$repo/_output/ci-windows"
work=$(mktemp -d "$repo/_output/ci-windows/.stage-restore.XXXXXX")
cleanup() { rm -rf "$work"; }
trap cleanup EXIT

base=https://joey-cage.123u.com/releases
curl -fsS --retry 2 --max-time 60 "$base/releases.json" -o "$work/releases.json"
curl -fsS --retry 2 --max-time 60 "$base/releases.json.sig" -o "$work/releases.json.sig"

public_key=$(sed -n 's/^const joeyReleasePublicKey = "\(.*\)"$/\1/p' "$repo/internal/appupdate/joey_channel.go")
[[ -n "$public_key" ]] || die '无法从 internal/appupdate/joey_channel.go 读取发布公钥'
node -e '
  const crypto = require("crypto"), fs = require("fs");
  const raw = Buffer.from(process.argv[1], "base64");
  if (raw.length !== 32) process.exit(2);
  const key = crypto.createPublicKey({
    key: Buffer.concat([Buffer.from("302a300506032b6570032100", "hex"), raw]),
    format: "der", type: "spki",
  });
  const ok = crypto.verify(null, fs.readFileSync(process.argv[2]), key,
    Buffer.from(fs.readFileSync(process.argv[3], "utf8").trim(), "base64"));
  process.exit(ok ? 0 : 3);
' "$public_key" "$work/releases.json" "$work/releases.json.sig" ||
  die '发布清单签名校验失败'

meta=$(node -e '
  const fs = require("fs");
  const releases = JSON.parse(fs.readFileSync(process.argv[1], "utf8"));
  const wanted = process.argv[2] === "latest" ? null : process.argv[2];
  const release = wanted
    ? releases.find(r => r.tag_name === wanted || r.tag_name === "v" + wanted)
    : releases[0];
  if (!release) process.exit(2);
  const asset = release.assets.find(a => /-windows-amd64-setup\.exe$/.test(a.name));
  if (!asset) process.exit(3);
  process.stdout.write([release.tag_name, asset.name, asset.browser_download_url,
    asset.digest.replace(/^sha256:/, "")].join("\t"));
' "$work/releases.json" "$release") || die "发布清单里没有匹配的 Windows 安装包：$release"
IFS=$'\t' read -r tag asset_name asset_url expected_sha <<<"$meta"

if [[ -z "$archive" ]]; then
  archive="$work/$asset_name"
  printf '==> 下载 %s\n' "$tag"
  curl -fL --retry 3 --max-time 600 "$asset_url" -o "$archive"
fi

actual_sha=$(node -e '
  const crypto = require("crypto"), fs = require("fs");
  process.stdout.write(crypto.createHash("sha256")
    .update(fs.readFileSync(process.argv[1])).digest("hex"));
' "$archive")
[[ "$actual_sha" == "$expected_sha" ]] || die "安装包 SHA-256 不匹配（期望 $expected_sha，实际 $actual_sha）"

embedded_version=$(7z x -so "$archive" '$_55_/version.txt' 2>/dev/null | tr -d '\r\n') ||
  die '安装包里没有 version.txt'
upstream_version=$(tr -d '\r\n' < "$repo/VERSION")
[[ "$embedded_version" == "$upstream_version"-joey.* ]] ||
  die "安装包版本 $embedded_version 与仓库 VERSION $upstream_version 不匹配"

printf '==> 提取运行时\n'
7z x -y -o"$work/extracted" "$archive" \
  '$_55_/resources/dependencies.json' \
  '$_55_/resources/mihomo.exe' \
  '$_55_/resources/licenses/*' \
  '$_55_/resources/runtime/qemu/*' \
  '$_55_/resources/runtime/openssh/*' \
  '$_55_/resources/runtime/conpty/*' \
  '$_55_/resources/runtime/MicrosoftEdgeWebView2RuntimeInstallerX64.exe' >/dev/null
src="$work/extracted/\$_55_/resources"
[[ -d "$src/runtime/qemu" && -d "$src/runtime/openssh" && -d "$src/runtime/conpty" ]] ||
  die '安装包运行时目录不完整'

cmp -s "$src/dependencies.json" "$repo/packaging/windows/dependencies.json" ||
  die '安装包内嵌 dependencies.json 与仓库不一致'

node -e '
  const fs = require("fs"), path = require("path"), crypto = require("crypto");
  const root = process.argv[1];
  const manifest = JSON.parse(fs.readFileSync(path.join(root, "cage-build.json"), "utf8"));
  const deps = JSON.parse(fs.readFileSync(process.argv[2], "utf8"));
  if (manifest.source !== deps.qemuSource.commit) {
    console.error(`QEMU source ${manifest.source} != ${deps.qemuSource.commit}`);
    process.exit(2);
  }
  for (const file of manifest.files) {
    const actual = crypto.createHash("sha256")
      .update(fs.readFileSync(path.join(root, file.name))).digest("hex");
    if (actual.toUpperCase() !== file.sha256.toUpperCase()) {
      console.error(`QEMU runtime hash mismatch: ${file.name}`);
      process.exit(3);
    }
  }
  console.log(`verified QEMU ${manifest.source}, ${manifest.files.length} files`);
' "$src/runtime/qemu" "$repo/packaging/windows/dependencies.json"

stage="$work/Cage"
mkdir -p "$stage/resources/runtime"
cp -R "$src/runtime/qemu" "$src/runtime/openssh" "$src/runtime/conpty" "$stage/resources/runtime/"
cp "$src/runtime/MicrosoftEdgeWebView2RuntimeInstallerX64.exe" "$stage/resources/runtime/"
cp "$src/mihomo.exe" "$src/dependencies.json" "$stage/resources/"
cp -R "$src/licenses" "$stage/resources/licenses"
printf '%s' "$upstream_version" > "$stage/version.txt"

if [[ -e "$output" ]]; then
  previous="$output.previous-$(date +%Y%m%d%H%M%S)"
  mv "$output" "$previous"
  printf '已保留旧 stage：%s\n' "$previous"
fi
mkdir -p "$(dirname "$output")"
mv "$stage" "$output"

printf '\n已恢复 Windows QEMU stage：%s\n' "$output"
printf '来源：%s / %s\n' "$tag" "$asset_name"
printf 'SHA256：%s\n' "$actual_sha"
printf 'QEMU：%s（%s 个文件已校验）\n' \
  "$(node -e 'console.log(JSON.parse(require("fs").readFileSync(process.argv[1])).source)' "$output/resources/runtime/qemu/cage-build.json")" \
  "$(node -e 'console.log(JSON.parse(require("fs").readFileSync(process.argv[1])).files.length)' "$output/resources/runtime/qemu/cage-build.json")"
