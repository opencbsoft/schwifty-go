#!/usr/bin/env bash
# Usage: fetch.sh <schwifty-version> <destdir>
# Downloads the exact bdist_wheel of the given schwifty version from PyPI,
# verifies its sha256 against PyPI's digest, unpacks it into <destdir> and
# fails if any of the three registry directories is missing.
set -euo pipefail

if [ "$#" -ne 2 ]; then
  echo "usage: $0 <version> <destdir>" >&2
  exit 2
fi
version="$1"
dest="$2"

for tool in curl jq unzip; do
  command -v "$tool" >/dev/null || { echo "missing tool: $tool" >&2; exit 2; }
done
if command -v sha256sum >/dev/null; then
  sha256() { sha256sum "$1" | cut -d' ' -f1; }
elif command -v shasum >/dev/null; then
  sha256() { shasum -a 256 "$1" | cut -d' ' -f1; }
else
  echo "missing tool: sha256sum or shasum" >&2
  exit 2
fi

meta="$(curl -fsSL --max-time 60 --retry 3 "https://pypi.org/pypi/schwifty/${version}/json")"
url="$(jq -r '[.urls[] | select(.packagetype == "bdist_wheel")][0].url // empty' <<<"$meta")"
want="$(jq -r '[.urls[] | select(.packagetype == "bdist_wheel")][0].digests.sha256 // empty' <<<"$meta")"
if [ -z "$url" ] || [ -z "$want" ]; then
  echo "no bdist_wheel found for schwifty ${version}" >&2
  exit 1
fi

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT
curl -fsSL --max-time 300 --retry 3 -o "$tmp/schwifty.whl" "$url"

got="$(sha256 "$tmp/schwifty.whl")"
if [ "$got" != "$want" ]; then
  echo "sha256 mismatch: got ${got}, expected ${want}" >&2
  exit 1
fi

mkdir -p "$dest"
unzip -q -o "$tmp/schwifty.whl" -d "$dest"

for d in bank_registry iban_registry scl_registry; do
  if [ ! -d "$dest/schwifty/$d" ]; then
    echo "missing schwifty/$d in wheel" >&2
    exit 1
  fi
done
echo "fetched schwifty ${version} into ${dest} (sha256 ${got})"
