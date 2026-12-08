# shellcheck shell=bash
# Cage-Joey additions to build-guest.sh, sourced right after its argument
# checks (cwd is the repository or deploy-kit root). build-guest.sh only keeps
# the `source` line, the cage_stage_emit checkpoints and the
# cage_joey_install_tools call, so upstream changes rebase cleanly.
# scripts/bundle-cloud-kit.mjs ships this file next to build-guest.sh.

# Writes a CAGE_STAGE checkpoint to the descriptor lifecycle.sh passes in
# CAGE_PROGRESS_FD; does nothing for a manual build.
cage_stage_emit() {
  local fd="${CAGE_PROGRESS_FD:-}"
  [[ "$fd" =~ ^([3-9]|[1-9][0-9])$ ]] || return 0
  printf 'CAGE_STAGE:%s\n' "$1" >&"$fd" 2>/dev/null || true
}

# A credential-free HTTP proxy for tool downloads only. A non-empty
# CAGE_BUILD_HTTPS_PROXY wins over ~/.config/cage/build-https-proxy.
cage_build_https_proxy="${CAGE_BUILD_HTTPS_PROXY:-}"
cage_build_proxy_file="${XDG_CONFIG_HOME:-$HOME/.config}/cage/build-https-proxy"
if [[ -z "$cage_build_https_proxy" && -e "$cage_build_proxy_file" ]]; then
  [[ -f "$cage_build_proxy_file" && -r "$cage_build_proxy_file" ]] || {
    echo 'Cannot read the build HTTPS proxy file.' >&2; exit 1;
  }
  cage_build_https_proxy=$(<"$cage_build_proxy_file")
fi
if [[ -n "$cage_build_https_proxy" ]]; then
  [[ "$cage_build_https_proxy" =~ ^http://[a-zA-Z0-9.-]+:([0-9]{1,5})$ ]] &&
    (( 10#${BASH_REMATCH[1]} >= 1 && 10#${BASH_REMATCH[1]} <= 65535 )) || {
    echo 'The build HTTPS proxy must be an http://host:port URL without credentials.' >&2; exit 1;
  }
fi

# Runs the tool installer from stdin in the build container. The proxy is
# passed to this exec only, never stored in the committed container's config.
cage_joey_install_tools() (
  cage_tools_args=(--interactive --user cage --workdir /home/cage)
  if [[ -n "$cage_build_https_proxy" ]]; then
    export HTTPS_PROXY="$cage_build_https_proxy" https_proxy="$cage_build_https_proxy"
    cage_tools_args+=(--env HTTPS_PROXY --env https_proxy)
  fi
  engine exec "${cage_tools_args[@]}" "$cage_container_id" bash -l
)
