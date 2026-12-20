#!/usr/bin/env bash
# Check tracked and new, non-ignored Go files without rewriting them. Keep Git
# discovery separate so a failure cannot be hidden by a successful gofmt.
set -eu
files=$(mktemp)
trap 'rm -f "$files"' EXIT
git ls-files --cached --others --exclude-standard -z -- '*.go' > "$files"
status=0
while IFS= read -r -d '' file; do
  # A locally deleted tracked file has no contents to format.
  [ -e "$file" ] || continue
  unformatted=$(gofmt -l "./$file")
  if [ -n "$unformatted" ]; then
    printf '%s\n' "$unformatted"
    status=1
  fi
done < "$files"
exit "$status"
