#!/usr/bin/env bash
# Regenerate testdata/parity.json.gz with Python schwifty pinned in
# SCHWIFTY_VERSION, and Python and pycountry pinned in tools/pins.env (the same
# environment as tools/pyref/gen.sh; the corpus header records both).
# Inspect with: zcat testdata/parity.json.gz | jq '.iban | length'
# Gzip is deterministic (-n: no name/mtime in the header).
set -euo pipefail
cd "$(dirname "$0")/../.."
. tools/pins.env
tmp="$(mktemp)"
trap 'rm -f "$tmp"' EXIT
uv run --no-project --isolated --python "$PYTHON" \
  --with "schwifty==$(cat SCHWIFTY_VERSION)" --with "pycountry==$PYCOUNTRY" \
  python -I tools/parity/gen.py | gzip -n -9 > "$tmp"
mkdir -p testdata
chmod 644 "$tmp"
mv "$tmp" testdata/parity.json.gz
trap - EXIT
