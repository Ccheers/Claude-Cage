#!/bin/bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
APP_ROOT="$(cd "$SCRIPT_DIR/.." && pwd)"

if [[ "${codo_deploy_env:-prod}" != "prod" ]]; then
    echo "joey-cage-site 仅支持 prod 生产环境" >&2
    exit 1
fi

image_tag="${codo_image_tag:-latest}"
namespace="${codo_deploy_namespace:-joey-cage}"
kubeconfig_path="${CODO_vc_sh_aigc_prod_kubeconfig:-$HOME/.kube/ai-vc-sh-prod.kubeconfig}"
values_file="$APP_ROOT/conf/prod/joey_cage_site.yaml"
set --
if [[ -f "$values_file" ]]; then
    set -- --values "$values_file"
fi

helm --kubeconfig "$kubeconfig_path" upgrade joey-cage-site "$APP_ROOT/chart/joey-cage-site" \
    --namespace "$namespace" \
    "$@" \
    --set-string "image.tag=$image_tag" \
    --set-string "podAnnotations.joey-deployed-at=$(date -u +%Y-%m-%dT%H:%M:%SZ)" \
    --install --create-namespace --wait --atomic --timeout 10m

echo "生产部署完成：https://joey-cage.123u.com"
helm --kubeconfig "$kubeconfig_path" status joey-cage-site --namespace "$namespace"
