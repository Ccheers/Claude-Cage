#!/bin/bash
# Builds and pushes the site image from an already staged release.
#
# Installers are built and signed on the packaging Mac (macOS app, Windows
# cross-build and the release key all live there), so `make release` runs
# there, not in CI. A pipeline can still build the image if releases/ is
# provided as an artifact.
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
APP_ROOT="$(cd "$SCRIPT_DIR/.." && pwd)"

: "${CODO_HARBOR_USER:?请注入 Harbor 用户名 CODO_HARBOR_USER}"
: "${CODO_HARBOR_PASSWORD:?请注入 Harbor 密码 CODO_HARBOR_PASSWORD}"
[[ -s "$APP_ROOT/releases/releases.json" && -s "$APP_ROOT/releases/releases.json.sig" ]] ||
    { echo "缺少已暂存的发布版本：先在打包机上运行 make release" >&2; exit 1; }

version=$(node -e 'process.stdout.write(require(process.argv[1])[0].tag_name.slice(1))' "$APP_ROOT/releases/releases.json")
image_tag="${codo_image_tag:-$version-$(date +%Y%m%d%H%M%S)}"

# 登录凭据只保存在本次运行的临时目录。
export DOCKER_CONFIG
DOCKER_CONFIG="$(mktemp -d)"
trap 'rm -rf "$DOCKER_CONFIG"' EXIT
printf '%s' "$CODO_HARBOR_PASSWORD" |
    docker login harbor.123u.com --username "$CODO_HARBOR_USER" --password-stdin

make -C "$APP_ROOT" docker-allx TAG="$image_tag" PLATFORM="${PLATFORM:-linux/amd64}"

printf '###SOF###{"image_tag":"%s"}###EOF###\n' "$image_tag"
