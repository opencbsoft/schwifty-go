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
  # GH_STUB_NO_RELEASE: 1 (no tag has a release) or the tags without one.
  if [ -n "${GH_STUB_VIEW_ERROR:-}" ]; then echo "$GH_STUB_VIEW_ERROR" >&2; exit 1; fi
  case " ${GH_STUB_NO_RELEASE:-} " in
  " 1 " | *" $3 "*) echo "release not found" >&2; exit 1 ;;
  esac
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
# publish must run no Python: these stubs stand in front of the real ones and
# record any call.
NOPY="$T/nopy"
mkdir -p "$NOPY"
for py in uv uvx python python3; do
  printf '#!/usr/bin/env bash\necho "%s $*" >>"$PY_LOG"\nexit 1\n' "$py" >"$NOPY/$py"
  chmod +x "$NOPY/$py"
done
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
# Two data releases (v0.1.1, v0.1.2).
cp -R "$T/pristine-v011.git" "$T/pristine-v012.git"
git -C "$T/pristine-v012.git" tag -a v0.1.2 -m v0.1.2 "$seed_sha"
# A hand-made pre-release tag after v0.1.0 (sorted after v0.1.1 by git).
cp -R "$T/pristine.git" "$T/pristine-rc.git"
git -C "$T/pristine-rc.git" tag -a v0.1.1-rc1 -m v0.1.1-rc1 "$seed_sha"

# pypi_json <version>: PyPI's JSON with that one final release, unless
# PYPI_JSON holds the whole document.
pypi_json() {
  if [ -n "${PYPI_JSON:-}" ]; then
    printf '%s\n' "$PYPI_JSON"
  else
    printf '{"info": {"version": "%s"}, "releases": {"%s": [{"yanked": false}]}}\n' "$1" "$1"
  fi
}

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
  pypi_json "$version" >"$T/$name.pypi.json"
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

# 3. Only a pre-release on PyPI: error (no final release).
run_case prerelease 2026.12.0rc1
check "pre-release only: error exit" is_error
check "pre-release only: says pre-release" out_has "pre-release"
check "pre-release only: main unchanged" is "$(remote_main)" "$seed_sha"
check "pre-release only: gh not called" gh_silent
# A pre-release newer than our final release is skipped.
PYPI_JSON='{"releases": {"2026.11.4": [{"yanked": false}], "2026.12.0rc1": [{"yanked": false}]}}' \
  run_case prenewer x
check "newer pre-release: exit 0" is "$RC" 0
check "newer pre-release: says skipping" out_has "skipping the pre-release 2026.12.0rc1"
check "newer pre-release: nothing to do" out_has "nothing to do"
check "newer pre-release: main unchanged" is "$(remote_main)" "$seed_sha"

# 3b. Yanked releases (PEP 592: every file yanked).
PYPI_JSON='{"releases": {"2026.11.4": [{"yanked": false}], "2026.11.5": [{"yanked": true, "yanked_reason": "bad data"}, {"yanked": true}]}}' \
  run_case yankednew x
check "newest yanked: exit 0" is "$RC" 0
check "newest yanked: says skipping" out_has "skipping the yanked release 2026.11.5"
check "newest yanked: main unchanged" is "$(remote_main)" "$seed_sha"
check "newest yanked: no tag" no_ref refs/tags/v0.1.1
PYPI_JSON='{"releases": {"2026.11.3": [{"yanked": false}], "2026.11.4": [{"yanked": true, "yanked_reason": "broken `wheel` $(x)"}]}}' \
  run_case yankedours x
check "ours yanked: exit 0" is "$RC" 0
check "ours yanked: warning" out_has "::warning title=schwifty 2026.11.4 yanked::"
check "ours yanked: reason, sanitised" out_has "yanked on PyPI (broken  wheel   (x))"
check "ours yanked: main unchanged" is "$(remote_main)" "$seed_sha"
check "ours yanked: gh not called" gh_silent
PYPI_JSON='{"releases": {"2026.11.3": [{"yanked": false}], "2026.11.4": [{"yanked": true}, {"yanked": false}]}}' \
  run_case partlyyanked x
check "ours partly yanked: still counts, exit 0" is "$RC" 0
check "ours partly yanked: nothing to do" out_has "nothing to do"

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
check "data: release created" gh_called "release create v0.1.1 --verify-tag --notes Date\\\\ din\\\\ schwifty\\\\ 2026.11.5"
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
check "self-heal: release created" gh_called "release create v0.1.1 --verify-tag --notes Date\\\\ din\\\\ schwifty\\\\ 2026.11.4"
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

# 13b. Release repair checks every stable tag, ignores pre-release tags.
PRISTINE="$T/pristine-v012.git" run_case healold 2026.11.4 GH_STUB_NO_RELEASE=v0.1.1
check "older tag without release: exit 0" is "$RC" 0
check "older tag without release: release created" gh_called "release create v0.1.1 --verify-tag"
check "older tag without release: newest looked up" gh_called "release view v0.1.2"
check "older tag without release: no release for v0.1.2" gh_not_called "release create v0.1.2"
PRISTINE="$T/pristine-rc.git" run_case rcdata 2026.11.5
check "pre-release tag: data release exit 0" is "$RC" 0
check "pre-release tag: tagged v0.1.1" is "$(git -C "$R" rev-parse 'v0.1.1^{commit}')" "$(remote_main)"
check "pre-release tag: not looked up" gh_not_called "release view v0.1.1-rc1"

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

# 15. prepare and publish run separately, as in the workflow; publish treats
# the prepared directory as untrusted and runs no Python.
# prepare_out <name> <version> [VAR=value...]: runs sync.sh prepare in a fresh
# clone of pristine.git into $P.
prepare_out() {
  local name="$1" version="$2"
  shift 2
  local r="$T/$name-prep.git" c="$T/$name-prep"
  P="$T/$name.prepared"
  cp -R "$T/pristine.git" "$r"
  git clone -q "$r" "$c"
  pypi_json "$version" >"$T/$name.prep.json"
  (cd "$c" && env PYPI_URL="file://$T/$name.prep.json" FETCH="$B/fetch" WHEELS="$W" \
    REGEN="$REGEN_OK" GOTEST="$GOTEST_OK" PATH="$B:$PATH" "$@" \
    bash "$SYNC" prepare "$P") >"$T/$name.prep.out" 2>&1 ||
    { echo "prepare failed for $name" >&2; cat "$T/$name.prep.out" >&2; exit 1; }
}
# publish_case <name> [VAR=value...]: runs sync.sh publish $P in a fresh clone
# of a fresh remote, with Python and uv replaced by recording stubs; sets RC,
# R, C, OUT, GHL and PYL (Python calls).
publish_case() {
  local name="$1"
  shift
  R="$T/$name.git"
  C="$T/$name"
  OUT="$T/$name.out"
  GHL="$T/$name.gh"
  PYL="$T/$name.py"
  cp -R "$T/pristine.git" "$R"
  git clone -q "$R" "$C"
  : >"$GHL"
  set +e
  (cd "$C" && env GOTEST="$GOTEST_OK" GH_LOG="$GHL" PY_LOG="$PYL" PATH="$NOPY:$B:$PATH" "$@" \
    bash "$SYNC" publish "$P") >"$OUT" 2>&1
  RC=$?
  set -e
  echo "# $name (publish): exit $RC"
  sed 's/^/#   /' "$OUT"
}
# retamper <commands>: rewrites $P/changes.patch as the prepared patch plus the
# changes the commands make.
retamper() {
  local c="$T/tamper$((++tampers))"
  git clone -q "$T/pristine.git" "$c"
  (cd "$c" && git apply --index "$P/changes.patch" && eval "$1" && git add -A &&
    git diff --cached --binary --full-index --no-renames HEAD >"$P/changes.patch") ||
    { echo "retamper failed: $1" >&2; exit 1; }
}
set_meta() { sed -i.bak "s/^$1=.*/$1=$2/" "$P/meta" && rm -f "$P/meta.bak"; }
tampers=0
no_python() { [ ! -s "$PYL" ]; }
rejected() { # description prefix: error exit, nothing pushed, clean worktree
  check "$1: error exit" is_error
  check "$1: main unchanged" is "$(remote_main)" "$seed_sha"
  check "$1: no tag" no_ref refs/tags/v0.1.1
  check "$1: no PR or release" gh_no_writes
  check "$1: worktree clean" clean_tree
}

prepare_out split 2026.11.5
check "split prepare: meta" is "$(cat "$P/meta")" "$(printf 'format=1\nkind=release\nversion=2026.11.5\nbase=%s' "$seed_sha")"
check "split prepare: patch written" test -s "$P/changes.patch"
publish_case split
check "split publish: exit 0" is "$RC" 0
check "split publish: tag v0.1.1 on main" is "$(git -C "$R" rev-parse 'v0.1.1^{commit}')" "$(remote_main)"
check "split publish: data" is "$(remote_file main data/bank_registry/generated_de.json)" '[{"bank_code": "1", "name": "A2"}]'
check "split publish: corpus" is "$(remote_file main testdata/parity.json.gz)" "corpus 2026.11.5"
check "split publish: release created" gh_called "release create v0.1.1"
check "split publish: no Python run" no_python

prepare_out portsplit 2026.12.0
check "split prepare, code: kind port" grep -qx kind=port "$P/meta"
publish_case portsplit
check "split publish, code: exit 10" is "$RC" 10
check "split publish, code: PR created" gh_called "pr create"
check "split publish, code: no Python run" no_python

prepare_out badversion 2026.11.5
set_meta version '2026.11.5x'
publish_case badversion
rejected "meta version not YYYY.M.N"
check "meta version not YYYY.M.N: says so" out_has "unexpected version"
check "meta version not YYYY.M.N: no Python run" no_python

prepare_out shellversion 2026.11.5
set_meta version '2026.11.5;touch\ \/tmp\/x'
publish_case shellversion
rejected "meta line with shell characters"

prepare_out extrakey 2026.11.5
echo "GOTEST=true" >>"$P/meta"
publish_case extrakey
rejected "meta with an unknown key"

prepare_out dupkey 2026.11.5
echo "kind=port" >>"$P/meta"
publish_case dupkey
rejected "meta with a duplicate key"

prepare_out badkind 2026.11.5
set_meta kind bogus
publish_case badkind
rejected "unknown kind"

prepare_out badbase 2026.11.5
set_meta base 0123456789abcdef0123456789abcdef01234567
publish_case badbase
rejected "other base commit"

prepare_out notnewer 2026.11.5
set_meta version 2026.11.3
publish_case notnewer
rejected "version not newer"

prepare_out nothingother 2026.11.5
set_meta kind nothing
publish_case nothingother
rejected "kind nothing for another version"

prepare_out gofile 2026.11.5
retamper 'echo "package schwifty" >evil.go'
publish_case gofile
rejected "patch adds a Go file"
check "patch adds a Go file: names it" out_has "may not change evil.go"

prepare_out workflow 2026.11.5
retamper 'mkdir -p .github/workflows && echo "on: push" >.github/workflows/evil.yml'
publish_case workflow
rejected "patch adds a workflow"

prepare_out releasetables 2026.11.5
retamper 'echo "// changed" >>internal/pyref/tables.go'
publish_case releasetables
rejected "release patch changes the tables"

prepare_out symlink 2026.11.5
retamper 'ln -s ../../go.mod data/bank_registry/link.json'
publish_case symlink
rejected "patch adds a symlink"

prepare_out exec 2026.11.5
retamper 'chmod +x data/bank_registry/manual_xx.json'
publish_case exec
rejected "patch makes a file executable"

prepare_out otherdir 2026.11.5
retamper 'mkdir -p data/other && echo "{}" >data/other/x.json'
publish_case otherdir
rejected "patch adds another data directory"

prepare_out versionfile 2026.11.5
retamper 'echo 2026.11.6 >SCHWIFTY_VERSION'
publish_case versionfile
rejected "patch sets another SCHWIFTY_VERSION"

prepare_out garbage 2026.11.5
echo "not a patch" >"$P/changes.patch"
publish_case garbage
rejected "patch that is not a patch"

prepare_out publishtests 2026.11.5
publish_case publishtests GOTEST='echo "::error::injected"; echo "--- FAIL: TestParityIBAN"; exit 1'
rejected "tests fail in publish"
check "tests fail in publish: output fenced from workflow commands" out_has "::stop-commands::"

echo
echo "$passes passed, $fails failed"
[ "$fails" -eq 0 ]
