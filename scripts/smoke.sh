#!/bin/sh
# Emit only a successful, scrubbed replay manifest on stdout.
set -eu
cd "$(dirname "$0")/.."
dir=$(mktemp -d)
trap 'rm -f "$dir/replay.json"; rmdir "$dir"' EXIT
RIPPLE_SMOKE_MANIFEST="$dir/replay.json" go test -count=1 -timeout=3m ./tests/e2e >&2
cat "$dir/replay.json"
