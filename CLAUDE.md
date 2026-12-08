# Cage-Joey

This repository is the Cage-Joey fork of upstream `Lee-xeo/Claude-Cage`, kept rebaseable on upstream.

- Read `context/FORK.md` before changing code. Fork logic goes in fork-owned files (`joey_hooks.go` and feature files in Go packages, `ui/src/joey/`, `deploy/cloud/joey-*.sh`). An upstream file may only receive a one-line seam (import, call, field) that delegates to them.
- Every modified upstream file must be listed in `scripts/joey/seams.txt`; `bash scripts/joey/check-seams.sh` enforces it.
- Fork UI strings go in `ui/src/joey/locales/<lang>.json` (all 14 languages), never in `ui/src/locales/`.
- Domain terms are in `context/CONTEXT.md`; decisions are in `context/adr/`.
