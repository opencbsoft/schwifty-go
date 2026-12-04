#!/usr/bin/env bash
# Regenerate internal/pyref/tables.go from the reference Python: str.upper and
# \s/\d depend on the Unicode database of the Python version, the country codes
# on pycountry (which schwifty does not pin). Both pins live in tools/pins.env,
# shared with tools/parity/gen.sh so that the tables and the corpus come from
# the same environment (TestParityPins checks it). The tables do not depend on
# schwifty, so a data-only schwifty release leaves them unchanged.
set -euo pipefail
cd "$(dirname "$0")/../.."
. tools/pins.env
tmp="$(mktemp)"
trap 'rm -f "$tmp"' EXIT
uv run --no-project --isolated --python "$PYTHON" --with "pycountry==$PYCOUNTRY" \
  python -I tools/pyref/gen.py > "$tmp"
gofmt -w "$tmp"
chmod 644 "$tmp"
mv "$tmp" internal/pyref/tables.go
trap - EXIT
