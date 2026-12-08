#!/usr/bin/env bash
# Lists the upstream files that the Cage-Joey fork modifies, with line counts,
# and fails when one is not declared in scripts/joey/seams.txt. Files the
# fork adds are not listed: they never conflict on rebase.
#
#   bash scripts/joey/check-seams.sh [upstream-commit]
#
# The default base is scripts/joey/UPSTREAM_BASE; update it after each rebase.
set -euo pipefail
cd "$(dirname "$0")/../.."
base=${1:-$(<scripts/joey/UPSTREAM_BASE)}
if ! git cat-file -e "$base^{commit}" 2>/dev/null; then
  echo "Upstream base $base is not in this clone; fetch full history first." >&2
  exit 2
fi
declared=$(sed -e 's/#.*//' -e '/^[[:space:]]*$/d' scripts/joey/seams.txt | awk '{print $1}' | sort -u)
status=0
total=0
printf '%6s %6s  %s\n' added removed 'upstream file'
while IFS=$'\t' read -r added removed path; do
  [[ -n "$path" ]] || continue
  mark=''
  if ! grep -qxF -- "$path" <<<"$declared"; then mark='  <- not in scripts/joey/seams.txt'; status=1; fi
  printf '%6s %6s  %s%s\n' "$added" "$removed" "$path" "$mark"
  [[ "$added" == - ]] || total=$((total + added + removed))
done < <(git diff --numstat --no-renames --diff-filter=MD "$base" -- .)
echo "$total changed lines in upstream files."
for path in $declared; do
  if git diff --quiet "$base" -- "$path" 2>/dev/null; then echo "Note: $path is declared but no longer modified; remove it from seams.txt."; fi
done
if (( status )); then
  echo 'Move the change into a fork file and leave a one-line hook, or declare the seam with a reason.' >&2
fi
exit "$status"
