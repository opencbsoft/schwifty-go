#!/usr/bin/env bash
# Offline tests for tools/sync/sync.sh. PyPI, the wheel download, the
# regeneration, the Go tests and gh are stubs; git runs in temporary clones of
# a local bare remote, so nothing here touches the network or this checkout.
# The PEP 440 comparison runs for real through uv (packaging from uv's cache).
set -euo pipefail

here="$(cd "$(dirname "$0")" && pwd)"
SYNC="$here/sync.sh"
T="$(mktemp -d)"
trap '[ -n "${KEEP:-}" ] || rm -rf "$T"' EXIT

export GIT_AUTHOR_NAME=test GIT_AUTHOR_EMAIL=test@example.invalid
export GIT_COMMITTER_NAME=test GIT_COMMITTER_EMAIL=test@example.invalid
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1

passes=0
fails=0
check() { # description command...
  local desc="$1"
  shift
  if "$@"; then
    passes=$((passes + 1))
    echo "ok   - $desc"
  else
    fails=$((fails + 1))
    echo "FAIL - $desc"
  fi
}

# --- fixture wheels: unpacked directories, as fetch.sh leaves them ----------
W="$T/wheels"
mkwheel() { # version
  local d="$W/$1/schwifty"
  mkdir -p "$d/checksum" "$d/bank_registry" "$d/iban_registry" "$d/scl_registry" \
    "$W/$1/schwifty-$1.dist-info"
  echo "from importlib.metadata import version" >"$d/__init__.py"
  echo "def parse(s): return s" >"$d/iban.py"
  echo "def validate(s): return True" >"$d/checksum/germany.py"
  echo '[{"bank_code": "1", "name": "A"}]' >"$d/bank_registry/generated_de.json"
  echo '[{"bank_code": "2", "name": "B"}]' >"$d/bank_registry/generated_ro.json"
  echo "# not data" >"$d/bank_registry/README.md"
  echo '{"DE": {"bban_spec": "8!n10!n"}}' >"$d/iban_registry/generated.json"
  echo '[]' >"$d/scl_registry/generated.json"
  echo "Version: $1" >"$W/$1/schwifty-$1.dist-info/METADATA"
}
mkwheel 2026.11.4
# JSON only: one record changed, one file added, one removed.
mkwheel 2026.11.5
echo '[{"bank_code": "1", "name": "A2"}]' >"$W/2026.11.5/schwifty/bank_registry/generated_de.json"
echo '[{"bank_code": "3", "name": "C"}]' >"$W/2026.11.5/schwifty/bank_registry/manual_xx.json"
rm "$W/2026.11.5/schwifty/bank_registry/generated_ro.json"
# Code changed in checksum/ (and data too).
mkwheel 2026.12.0
echo "def validate(s): return False" >"$W/2026.12.0/schwifty/checksum/germany.py"
echo '[{"bank_code": "1", "name": "A3"}]' >"$W/2026.12.0/schwifty/bank_registry/generated_de.json"
# A broken release without bank_registry.
mkwheel 2026.12.1
rm -r "$W/2026.12.1/schwifty/bank_registry"
# Code changed to a run of 3-byte characters, to cut the PR diff inside it.
# The diff is "--- a/…py\n" (35 characters), "+++ b/…py\n" (35),
# "@@ -1 +1 @@\n" (12), "-def validate(s): return True\n" (30), "+# " (3):
# the euros start at character 115.
mkwheel 2026.12.2
printf '# %s\n' "$(printf '€%.0s' $(seq 300))" >"$W/2026.12.2/schwifty/checksum/germany.py"

# --- stubs --------------------------------------------------------------------
B="$T/bin"
mkdir -p "$B"
cat >"$B/fetch" <<'EOF'
#!/usr/bin/env bash
# fetch stub: "download" a fixture wheel into $2.
set -euo pipefail
[ -d "$WHEELS/$1" ] || { echo "fetch stub: no wheel for $1" >&2; exit 1; }
mkdir -p "$2"
cp -R "$WHEELS/$1/." "$2/"
echo "fetched $1 (stub)"
EOF
cat >"$B/gh" <<'EOF'
#!/usr/bin/env bash
# gh stub: records every call, answers pr list from $GH_STUB_PRS.
{ printf 'gh'; printf ' %q' "$@"; printf '\n'; } >>"$GH_LOG"
case "${1:-} ${2:-}" in
"pr list") printf '%s\n' "${GH_STUB_PRS:-[]}" ;;
"release view")
  if [ -n "${GH_STUB_VIEW_ERROR:-}" ]; then echo "$GH_STUB_VIEW_ERROR" >&2; exit 1; fi
  if [ -n "${GH_STUB_NO_RELEASE:-}" ]; then echo "release not found" >&2; exit 1; fi
  echo '{"tagName": "x"}'
  ;;
"pr create")
  while [ "$#" -gt 0 ]; do
    if [ "$1" = "--body-file" ]; then cp "$2" "$GH_LOG.body"; fi
    shift
  done
  echo "https://github.invalid/pull/1"
  ;;
"release create") echo "https://github.invalid/releases/1" ;;
esac
exit 0
EOF
chmod +x "$B/fetch" "$B/gh"
# The regeneration stub stands for tools/parity/gen.sh and tools/pyref/gen.sh:
# it rewrites the corpus from SCHWIFTY_VERSION and leaves the tables alone.
REGEN_OK='printf "corpus %s\n" "$(cat SCHWIFTY_VERSION)" >testdata/parity.json.gz'
GOTEST_OK='echo "ok  github.com/opencbsoft/schwifty-go"'

# --- the repository under sync ---------------------------------------------
seed="$T/seed"
mkdir -p "$seed/data" "$seed/testdata" "$seed/internal/pyref" "$seed/tools"
echo 2026.11.4 >"$seed/SCHWIFTY_VERSION"
for d in bank_registry iban_registry scl_registry; do
  mkdir -p "$seed/data/$d"
  cp "$W/2026.11.4/schwifty/$d/"*.json "$seed/data/$d/"
done
echo "corpus 2026.11.4" >"$seed/testdata/parity.json.gz"
echo "// tables" >"$seed/internal/pyref/tables.go"
printf 'PYTHON=3.13.18\nPYCOUNTRY=26.2.16\n' >"$seed/tools/pins.env"
git -C "$seed" init -q -b main
git -C "$seed" add -A
git -C "$seed" commit -q -m "seed"
git -C "$seed" tag -a v0.1.0 -m v0.1.0
git clone -q --bare "$seed" "$T/pristine.git"
seed_sha="$(git -C "$seed" rev-parse HEAD)"
# A remote whose newest tag is a data release (v0.1.1).
cp -R "$T/pristine.git" "$T/pristine-v011.git"
git -C "$T/pristine-v011.git" tag -a v0.1.1 -m v0.1.1 "$seed_sha"

# run_case <name> <pypi version> [VAR=value...]: runs sync.sh in a fresh clone
# of a fresh remote (a copy of $PRISTINE, default pristine.git), after running
# $PREP in the clone; sets RC, R (remote), C (clone), OUT, GHL (gh log).
run_case() {
  local name="$1" version="$2"
  shift 2
  R="$T/$name.git"
  C="$T/$name"
  OUT="$T/$name.out"
  GHL="$T/$name.gh"
  cp -R "${PRISTINE:-$T/pristine.git}" "$R"
  git clone -q "$R" "$C"
  (cd "$C" && eval "${PREP:-}") >/dev/null 2>&1 || { echo "PREP failed for $name" >&2; exit 1; }
  printf '{"info": {"version": "%s"}}\n' "$version" >"$T/$name.pypi.json"
  : >"$GHL"
  set +e
  (cd "$C" && env PYPI_URL="file://$T/$name.pypi.json" FETCH="$B/fetch" WHEELS="$W" \
    REGEN="$REGEN_OK" GOTEST="$GOTEST_OK" GH_LOG="$GHL" PATH="$B:$PATH" "$@" \
    bash "$SYNC") >"$OUT" 2>&1
  RC=$?
  set -e
  echo "# $name (pypi $version): exit $RC"
  sed 's/^/#   /' "$OUT"
}

euros_in_body() {
  uv run --quiet --no-project python -I -c 'import sys; print(open(sys.argv[1], encoding="utf-8").read().count("\u20ac"))' "$GHL.body"
}
utf8_body() { uv run --quiet --no-project python -I -c 'import sys; open(sys.argv[1], encoding="utf-8").read()' "$GHL.body"; }
is() { [ "$1" = "$2" ] || { echo "    got '$1', want '$2'" >&2; return 1; }; }
is_error() { [ "$RC" -ne 0 ] && [ "$RC" -ne 10 ] || { echo "    exit $RC" >&2; return 1; }; }
remote_main() { git -C "$R" rev-parse refs/heads/main; }
remote_file() { git -C "$R" show "$1:$2"; }
has_ref() { git -C "$R" rev-parse -q --verify "$1" >/dev/null; }
no_ref() { ! has_ref "$1"; }
gh_called() { grep -q -- "$1" "$GHL"; }
gh_not_called() { ! grep -q -- "$1" "$GHL"; }
gh_silent() { [ ! -s "$GHL" ]; }
gh_no_writes() { ! grep -qE -- "^gh (pr create|release create|label create)" "$GHL"; }
clean_tree() { [ -z "$(git -C "$C" status --porcelain)" ]; }
out_has() { grep -qi -- "$1" "$OUT"; }
body_has() { grep -qF -- "$1" "$GHL.body"; }
same_data() { diff -r "$seed/data" "$C/data" >/dev/null; }

# 1. Same version on PyPI: nothing to do.
run_case equal 2026.11.4
check "equal: exit 0" is "$RC" 0
check "equal: says nothing to do" out_has "nothing to do"
check "equal: main unchanged" is "$(remote_main)" "$seed_sha"
check "equal: gh not called" gh_silent

# 2. Lower version on PyPI: error.
run_case lower 2026.11.3
check "lower: error exit" is_error
check "lower: main unchanged" is "$(remote_main)" "$seed_sha"
check "lower: no tag" no_ref refs/tags/v0.1.1
check "lower: gh not called" gh_silent

# 3. Pre-release on PyPI: error.
run_case prerelease 2026.12.0rc1
check "pre-release: error exit" is_error
check "pre-release: says pre-release" out_has "pre-release"
check "pre-release: main unchanged" is "$(remote_main)" "$seed_sha"
check "pre-release: gh not called" gh_silent

# 4. Wheel without bank_registry: error, data/ untouched.
run_case nobank 2026.12.1
check "no bank_registry: error exit" is_error
check "no bank_registry: names the missing directory" out_has "bank_registry"
check "no bank_registry: data/ unchanged" same_data
check "no bank_registry: SCHWIFTY_VERSION unchanged" is "$(cat "$C/SCHWIFTY_VERSION")" 2026.11.4
check "no bank_registry: worktree clean" clean_tree
check "no bank_registry: main unchanged" is "$(remote_main)" "$seed_sha"
check "no bank_registry: no PR, release or label" gh_no_writes

# 5. Only JSON changed, tests pass: commit on main, tag v0.1.1, release.
run_case data 2026.11.5
check "data: exit 0" is "$RC" 0
check "data: commit message" is "$(git -C "$R" log -1 --format=%s main)" "schwifty 2026.11.5: date actualizate"
check "data: commit on top of the old main" is "$(git -C "$R" rev-parse main~1)" "$seed_sha"
check "data: SCHWIFTY_VERSION" is "$(remote_file main SCHWIFTY_VERSION)" 2026.11.5
check "data: changed record" is "$(remote_file main data/bank_registry/generated_de.json)" '[{"bank_code": "1", "name": "A2"}]'
check "data: added file" has_ref "main:data/bank_registry/manual_xx.json"
check "data: removed file" no_ref "main:data/bank_registry/generated_ro.json"
check "data: README.md not copied" no_ref "main:data/bank_registry/README.md"
check "data: corpus regenerated" is "$(remote_file main testdata/parity.json.gz)" "corpus 2026.11.5"
check "data: tag v0.1.1 on main" is "$(git -C "$R" rev-parse 'v0.1.1^{commit}')" "$(remote_main)"
check "data: release created" gh_called "release create v0.1.1 --notes Date\\\\ din\\\\ schwifty\\\\ 2026.11.5"
check "data: no PR" gh_not_called "pr create"
check "data: no sync branch" no_ref refs/heads/sync/schwifty-2026.11.5

# 6. Python code changed (in checksum/): PR with label needs-port, exit 10.
run_case code 2026.12.0
check "code: exit 10" is "$RC" 10
check "code: main unchanged" is "$(remote_main)" "$seed_sha"
check "code: no tag" no_ref refs/tags/v0.1.1
check "code: branch pushed" has_ref refs/heads/sync/schwifty-2026.12.0
check "code: branch has the new version" is "$(remote_file sync/schwifty-2026.12.0 SCHWIFTY_VERSION)" 2026.12.0
check "code: branch has the new data" is "$(remote_file sync/schwifty-2026.12.0 data/bank_registry/generated_de.json)" '[{"bank_code": "1", "name": "A3"}]'
check "code: PR created" gh_called "pr create"
check "code: PR labelled needs-port" gh_called "--label needs-port"
check "code: PR from the sync branch" gh_called "--head sync/schwifty-2026.12.0"
check "code: PR body lists the changed file" body_has "schwifty/checksum/germany.py"
check "code: PR body has the diff" body_has "+def validate(s): return False"
check "code: no release" gh_not_called "release create"

# 7. The PR for this version already exists: exit 10, no duplicate.
run_case existing 2026.12.0 GH_STUB_PRS='[{"number": 7, "url": "https://github.invalid/pull/7"}]'
check "existing PR: exit 10" is "$RC" 10
check "existing PR: no new PR" gh_not_called "pr create"
check "existing PR: nothing pushed" no_ref refs/heads/sync/schwifty-2026.12.0
check "existing PR: main unchanged" is "$(remote_main)" "$seed_sha"
check "existing PR: worktree clean" clean_tree

# 8. Only JSON changed but the Go tests fail: PR with the test output.
run_case testfail 2026.11.5 GOTEST='echo "--- FAIL: TestParityIBAN (1 of 2 cases differ)"; exit 1'
check "tests fail: exit 10" is "$RC" 10
check "tests fail: main unchanged" is "$(remote_main)" "$seed_sha"
check "tests fail: no tag" no_ref refs/tags/v0.1.1
check "tests fail: branch pushed" has_ref refs/heads/sync/schwifty-2026.11.5
check "tests fail: PR labelled needs-port" gh_called "--label needs-port"
check "tests fail: PR body has the test output" body_has "--- FAIL: TestParityIBAN"
check "tests fail: no release" gh_not_called "release create"

# 9. Regenerated Python reference tables differ: a code change.
run_case tables 2026.11.5 REGEN="$REGEN_OK"' && echo "// changed" >>internal/pyref/tables.go'
check "tables: exit 10" is "$RC" 10
check "tables: main unchanged" is "$(remote_main)" "$seed_sha"
check "tables: PR body names the tables" body_has "internal/pyref/tables.go"
check "tables: branch has the new tables" is "$(remote_file sync/schwifty-2026.11.5 internal/pyref/tables.go | tail -1)" "// changed"

# 10. The regeneration fails: error, worktree restored.
run_case regenfail 2026.11.5 REGEN='echo boom >testdata/parity.json.gz; exit 3'
check "regen fails: error exit" is_error
check "regen fails: data/ restored" same_data
check "regen fails: worktree clean" clean_tree
check "regen fails: main unchanged" is "$(remote_main)" "$seed_sha"
check "regen fails: no PR, release or label" gh_no_writes

# 11. The diff is cut at the limit inside a run of multi-byte characters: the
# body is cut by characters, still valid UTF-8, and the PR is opened.
for limit in 130 131 132; do
  run_case "cut$limit" 2026.12.2 DIFF_LIMIT="$limit"
  check "cut at $limit: exit 10" is "$RC" 10
  check "cut at $limit: PR created" gh_called "pr create"
  check "cut at $limit: body is valid UTF-8" utf8_body
  check "cut at $limit: $((limit - 115)) characters of the run" is "$(euros_in_body)" "$((limit - 115))"
  check "cut at $limit: truncation noted" body_has "(diff truncated at $limit of 416 characters)"
done

# A failure while writing the PR body happens before any push.
run_case badlimit 2026.12.0 DIFF_LIMIT=not-a-number
check "PR body fails: error exit" is_error
check "PR body fails: no sync branch pushed" no_ref refs/heads/sync/schwifty-2026.12.0
check "PR body fails: no PR" gh_not_called "pr create"
check "PR body fails: worktree clean" clean_tree

# 12. Not on main, or main not level with the remote: error, nothing pushed.
PREP='git checkout -q -b feature && git commit -q --allow-empty -m wip' run_case feature 2026.11.5
check "feature branch: error exit" is_error
check "feature branch: says so" out_has "is not origin/main"
check "feature branch: main unchanged" is "$(remote_main)" "$seed_sha"
check "feature branch: no tag" no_ref refs/tags/v0.1.1
check "feature branch: no PR, release or label" gh_no_writes
PREP='git commit -q --allow-empty -m local' run_case ahead 2026.12.0
check "main ahead of remote: error exit" is_error
check "main ahead of remote: main unchanged" is "$(remote_main)" "$seed_sha"
check "main ahead of remote: no sync branch" no_ref refs/heads/sync/schwifty-2026.12.0
check "main ahead of remote: no PR, release or label" gh_no_writes

# 13. Release self-heal when the versions are equal.
PRISTINE="$T/pristine-v011.git" run_case heal 2026.11.4 GH_STUB_NO_RELEASE=1
check "self-heal: exit 0" is "$RC" 0
check "self-heal: release created" gh_called "release create v0.1.1 --notes Date\\\\ din\\\\ schwifty\\\\ 2026.11.4"
check "self-heal: main unchanged" is "$(remote_main)" "$seed_sha"
PRISTINE="$T/pristine-v011.git" run_case released 2026.11.4
check "release exists: exit 0" is "$RC" 0
check "release exists: looked up" gh_called "release view v0.1.1"
check "release exists: no release created" gh_not_called "release create"
run_case first 2026.11.4 GH_STUB_NO_RELEASE=1
check "v0.1.0 newest: exit 0" is "$RC" 0
check "v0.1.0 newest: never released by the sync" gh_not_called "release create"
PRISTINE="$T/pristine-v011.git" run_case viewerror 2026.11.4 GH_STUB_VIEW_ERROR="HTTP 502: Bad Gateway"
check "release lookup fails: error exit" is_error
check "release lookup fails: no release created" gh_not_called "release create"

# 14. The sync branch exists without an open PR (closed unmerged).
mkbranch() { # the version on the branch sync/schwifty-2026.12.0
  echo "git checkout -q -b sync/schwifty-2026.12.0 && echo $1 >SCHWIFTY_VERSION &&
    git commit -q --allow-empty -am old && git push -q origin sync/schwifty-2026.12.0 && git checkout -q main"
}
branch_sha() { git -C "$1" rev-parse refs/heads/sync/schwifty-2026.12.0; }
PREP="$(mkbranch 2026.12.0)" run_case reopen 2026.12.0
check "branch, same version: exit 10" is "$RC" 10
check "branch, same version: PR opened from it" gh_called "pr create --base main --head sync/schwifty-2026.12.0 --label needs-port"
check "branch, same version: body says reopened" body_has "Reopened from the existing branch"
check "branch, same version: body has the diff" body_has "+def validate(s): return False"
check "branch, same version: branch not pushed again" is "$(branch_sha "$R")" "$(branch_sha "$C")"
check "branch, same version: main unchanged" is "$(remote_main)" "$seed_sha"
check "branch, same version: worktree clean" clean_tree
check "branch, same version: data/ restored" same_data
PREP="$(mkbranch 2026.11.4)" run_case stalebranch 2026.12.0
check "branch, other version: error exit" is_error
check "branch, other version: says delete it" out_has "delete it"
check "branch, other version: no PR" gh_not_called "pr create"
check "branch, other version: branch untouched" is "$(branch_sha "$R")" "$(branch_sha "$C")"

echo
echo "$passes passed, $fails failed"
[ "$fails" -eq 0 ]
