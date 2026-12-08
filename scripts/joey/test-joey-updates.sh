#!/usr/bin/env bash
# Tests the Cage-Joey unsigned update channel (desktop/JoeyUpdates.swift).
set -euo pipefail
cd "$(dirname "$0")/../.."
[[ "$(uname -s)" == Darwin ]] || { echo 'Run on macOS.' >&2; exit 1; }
source scripts/macos-build-env.sh
macos_check_toolchain
temporary=$(mktemp -d)
trap 'rm -rf "$temporary"' EXIT
xcrun swiftc ${swift_flags[@]+"${swift_flags[@]}"} -DCAGE_JOEY -parse-as-library -framework Cocoa -framework Security \
  desktop/Updates.swift desktop/JoeyUpdates.swift desktop/JoeyUpdatesTests.swift -o "$temporary/joey-updates-tests"
"$temporary/joey-updates-tests"
