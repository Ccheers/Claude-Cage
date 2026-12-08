# Cage-Joey

This repository is the Cage-Joey fork of upstream `Lee-xeo/Claude-Cage`, kept rebaseable on upstream.

- Read `context/FORK.md` before changing code. Fork logic goes in fork-owned files (`joey_hooks.go` and feature files in Go packages, `ui/src/joey/`, `deploy/cloud/joey-*.sh`). An upstream file may only receive a one-line seam (import, call, field) that delegates to them.
- Every modified upstream file must be listed in `scripts/joey/seams.txt`; `bash scripts/joey/check-seams.sh` enforces it.
- Fork UI strings go in `ui/src/joey/locales/<lang>.json` (all 14 languages), never in `ui/src/locales/`.
- Releases: bump `scripts/joey/VERSION_SUFFIX`, package with `.agents/skills/cage-joey-packaging`, publish through `deploy/joey-cage-site` (see its README). Never regenerate the release signing key; pushing an image updates every installed client, so do it only when the user asks.
- Domain terms are in `context/CONTEXT.md`; decisions are in `context/adr/`.
