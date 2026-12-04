#!/usr/bin/env bash
# Usage: sync.sh  (run from the repository, on main, level with the remote)
#
# Syncs the module with the newest schwifty release on PyPI.
#
#   exit 0   nothing to do (SCHWIFTY_VERSION is the newest release; if the
#            newest tag has no GitHub release, it is created), or a data only
#            release: data/ replaced, corpus regenerated, tests green,
#            committed on main, tagged with the next patch version, released
#   exit 10  a pull request with the label needs-port was opened (or one is
#            already open) for the new version, because schwifty's Python code
#            changed, the regenerated Python reference tables changed, or the
#            tests failed; a human ports the change and merges it. A
#            sync/schwifty-<version> branch left without an open pull request
#            (one closed unmerged) gets a new pull request if it carries that
#            version; delete the branch to have it rebuilt.
#   other    error; the worktree is restored and nothing is pushed
#
# Every outside dependency can be replaced, which tools/sync/sync_test.sh does:
#   PYPI_URL  PyPI JSON of the project   (https://pypi.org/pypi/schwifty/json)
#   FETCH     wheel fetcher <version> <destdir>      (tools/sync/fetch.sh)
#   REGEN     regenerates the corpus and the Python reference tables
#             (tools/parity/gen.sh && tools/pyref/gen.sh)
#   GOTEST    runs the tests                                 (go test ./...)
#   gh        taken from PATH
# The pins in tools/pins.env (Python, pycountry) are never changed here: a new
# pin is a human decision.
set -Eeuo pipefail

ROOT="$(git rev-parse --show-toplevel)"
cd "$ROOT"
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

PYPI_URL="${PYPI_URL:-https://pypi.org/pypi/schwifty/json}"
FETCH="${FETCH:-$here/fetch.sh}"
REGEN="${REGEN:-bash tools/parity/gen.sh && bash tools/pyref/gen.sh}"
GOTEST="${GOTEST:-go test ./...}"
REMOTE="${REMOTE:-origin}"
BASE=main
REGISTRIES=(bank_registry iban_registry scl_registry)
TABLES=internal/pyref/tables.go
DIFF_LIMIT="${DIFF_LIMIT:-60000}" # characters of the diff in the PR body
TESTS_LIMIT=4000                  # trailing characters of the test output
FIRST_RELEASE=v0.1.0              # released by hand with its own notes

log() { echo "sync: $*"; }
die() {
  echo "sync: error: $*" >&2
  exit 1
}

tmp="$(mktemp -d)"
start_ref="$(git symbolic-ref -q --short HEAD || git rev-parse HEAD)"
start_sha="$(git rev-parse HEAD)"
pushed=0
on_exit() {
  local rc=$?
  set +e
  if [ "$rc" -ne 0 ] && [ "$rc" -ne 10 ] && [ "$pushed" -eq 0 ]; then
    # Undo local changes (the worktree was clean when we started).
    git checkout -q -f "$start_ref" 2>/dev/null
    git reset -q --hard "$start_sha"
    git clean -fdq -- data testdata internal/pyref
    [ -n "${branch:-}" ] && git branch -q -D "$branch" 2>/dev/null
    [ -n "${tag:-}" ] && git tag -d "$tag" >/dev/null 2>&1
  fi
  rm -rf "$tmp"
  exit "$rc"
}
trap on_exit EXIT
# Under set -e a failing command would exit with its own status, which could
# be 10; every unexpected failure is an error instead.
trap 'exit 1' ERR

[ -z "$(git status --porcelain)" ] || die "the worktree is not clean"
for tool in curl jq diff uv; do
  command -v "$tool" >/dev/null || die "missing tool: $tool"
done
# shellcheck source=../pins.env
[ -f tools/pins.env ] && . tools/pins.env

# Commits and tags go to main and branches start from it, so run only on a
# checkout that is exactly the remote's main.
git fetch -q --tags "$REMOTE" "+refs/heads/$BASE:refs/remotes/$REMOTE/$BASE"
[ "$(git rev-parse HEAD)" = "$(git rev-parse "refs/remotes/$REMOTE/$BASE")" ] ||
  die "HEAD ($start_ref) is not $REMOTE/$BASE; run the sync on an up-to-date $BASE"

# text_cut head|tail <chars> <file>: the first or last <chars> characters of a
# UTF-8 file, cut at a character boundary (invalid bytes become U+FFFD).
text_cut() {
  uv run --quiet --no-project python -I -c '
import sys
mode, n, path = sys.argv[1], int(sys.argv[2]), sys.argv[3]
s = open(path, "rb").read().decode("utf-8", "replace")
sys.stdout.buffer.write((s[:n] if mode == "head" else s[-n:] if n else "").encode())
' "$@"
}
# text_len <file>: the number of characters of a UTF-8 file.
text_len() {
  uv run --quiet --no-project python -I -c '
import sys
print(len(open(sys.argv[1], "rb").read().decode("utf-8", "replace")))
' "$1"
}

old="$(tr -d '[:space:]' <SCHWIFTY_VERSION)"
new="$(curl -fsSL --max-time 60 --retry 3 "$PYPI_URL" | jq -r '.info.version // empty')" ||
  die "cannot read $PYPI_URL"
[ -n "$new" ] || die "no info.version in $PYPI_URL"
# Versions end up in branch names, commit messages and paths.
[[ "$new" =~ ^[0-9][0-9A-Za-z.!+-]*$ ]] || die "unexpected version string '$new'"

if [ "$new" = "$old" ]; then
  log "nothing to do: schwifty $old is the newest release"
  # Self-heal: a data release whose gh release create failed after the push.
  last="$(git tag -l 'v[0-9]*.[0-9]*.[0-9]*' --sort=-v:refname | head -1)"
  if [ -n "$last" ] && [ "$last" != "$FIRST_RELEASE" ]; then
    if ! view="$(gh release view "$last" --json tagName 2>&1)"; then
      grep -qi "not found" <<<"$view" || die "gh release view $last failed: $view"
      tag_version="$(git show "$last:SCHWIFTY_VERSION" | tr -d '[:space:]')"
      gh release create "$last" --notes "Date din schwifty $tag_version" >/dev/null ||
        die "gh release create $last failed"
      log "created the missing release $last (schwifty $tag_version)"
    fi
  fi
  exit 0
fi

# PEP 440: the new version must be a final release greater than the old one.
verdict="$(uv run --quiet --no-project --with packaging python -I -c '
import sys
from packaging.version import Version
old, new = Version(sys.argv[1]), Version(sys.argv[2])
print("pre-release" if new.is_prerelease or new.is_devrelease
      else "newer" if new > old else "not-newer")
' "$old" "$new")" || die "cannot compare versions $old and $new"
case "$verdict" in
newer) ;;
pre-release) die "PyPI's newest schwifty is the pre-release $new; refusing to sync" ;;
*) die "PyPI's newest schwifty $new is not newer than $old" ;;
esac
log "schwifty $old -> $new"

branch_name="sync/schwifty-$new"
prs="$(gh pr list --head "$branch_name" --state open --json number,url)" || die "gh pr list failed"
if [ "$(jq length <<<"$prs")" -gt 0 ]; then
  log "a pull request for schwifty $new is already open: $(jq -r '.[0].url' <<<"$prs")"
  exit 10
fi
# A branch without an open pull request (closed unmerged, or gh pr create
# failed): reopen a pull request from it if it carries this version.
reuse_branch=0
if git ls-remote --exit-code -q --heads "$REMOTE" "$branch_name" >/dev/null; then
  git fetch -q "$REMOTE" "+refs/heads/$branch_name:refs/remotes/$REMOTE/$branch_name"
  branch_version="$(git show "refs/remotes/$REMOTE/$branch_name:SCHWIFTY_VERSION" 2>/dev/null | tr -d '[:space:]')"
  if [ "$branch_version" != "$new" ]; then
    die "branch $branch_name on $REMOTE has SCHWIFTY_VERSION '$branch_version', not $new, and no open pull request; delete it"
  fi
  reuse_branch=1
  log "branch $branch_name exists without an open pull request; opening one from it"
fi

# Fetch both wheels: the old one only to diff the Python code against.
for v in "$old" "$new"; do
  "$FETCH" "$v" "$tmp/$v" || die "cannot fetch schwifty $v"
  for d in "${REGISTRIES[@]}"; do
    [ -d "$tmp/$v/schwifty/$d" ] || die "the schwifty $v wheel has no schwifty/$d"
  done
done

# Code diff: every .py of the package, checksum/ included.
pyfiles() { (cd "$tmp/$1" && find schwifty -type f -name '*.py' | LC_ALL=C sort); }
mkdir -p "$tmp/py/a" "$tmp/py/b"
for side in a:"$old" b:"$new"; do
  dir="${side%%:*}"
  v="${side#*:}"
  pyfiles "$v" | while IFS= read -r f; do
    mkdir -p "$tmp/py/$dir/$(dirname "$f")"
    cp "$tmp/$v/$f" "$tmp/py/$dir/$f"
  done
done
changed=()
while IFS= read -r f; do
  if ! cmp -s "$tmp/py/a/$f" "$tmp/py/b/$f"; then
    changed+=("$f")
  fi
done < <({ pyfiles "$old"; pyfiles "$new"; } | LC_ALL=C sort -u)
# One unified diff per file, with stable labels (no temporary paths or times).
# An added or removed file is diffed against /dev/null.
for f in "${changed[@]+"${changed[@]}"}"; do
  a="$tmp/py/a/$f" b="$tmp/py/b/$f"
  [ -f "$a" ] || a=/dev/null
  [ -f "$b" ] || b=/dev/null
  diff -u --label "a/$f" --label "b/$f" "$a" "$b" || [ "$?" -eq 1 ] || die "diff of $f failed"
done >"$tmp/code.diff"
if [ "${#changed[@]}" -gt 0 ]; then
  log "Python code changed: ${changed[*]}"
else
  log "no Python code changed"
fi

# Replace the registries: the JSON files of the wheel, nothing else.
for d in "${REGISTRIES[@]}"; do
  rm -rf "data/$d"
  mkdir -p "data/$d"
  (cd "$tmp/$new/schwifty/$d" && find . -type f -name '*.json') | while IFS= read -r f; do
    mkdir -p "data/$d/$(dirname "$f")"
    cp "$tmp/$new/schwifty/$d/$f" "data/$d/$f"
  done
done
echo "$new" >SCHWIFTY_VERSION

log "regenerating the corpus and the reference tables"
bash -c "$REGEN" || die "regeneration failed"
tables_changed=0
git diff --quiet -- "$TABLES" || tables_changed=1
[ "$tables_changed" -eq 0 ] || log "$TABLES changed"

log "running the tests"
tests_ok=1
bash -c "$GOTEST" >"$tmp/tests.out" 2>&1 || tests_ok=0
cat "$tmp/tests.out"
[ "$tests_ok" -eq 1 ] || log "tests failed"

git add -A -- data SCHWIFTY_VERSION testdata internal/pyref
# Nothing outside those paths may have changed.
if ! git diff --quiet || [ -n "$(git ls-files --others --exclude-standard)" ]; then
  die "unexpected changes outside data/, testdata/, internal/pyref/: $(git status --porcelain | grep -v '^[MADR] ' | head -5)"
fi

if [ "$reuse_branch" -eq 0 ] && [ "${#changed[@]}" -eq 0 ] && [ "$tables_changed" -eq 0 ] &&
  [ "$tests_ok" -eq 1 ]; then
  last="$(git tag -l 'v[0-9]*.[0-9]*.[0-9]*' --sort=-v:refname | head -1)"
  [[ "$last" =~ ^v([0-9]+)\.([0-9]+)\.([0-9]+)$ ]] || die "no vX.Y.Z tag to increment (found '$last')"
  tag="v${BASH_REMATCH[1]}.${BASH_REMATCH[2]}.$((BASH_REMATCH[3] + 1))"
  git commit -q -m "schwifty $new: date actualizate"
  git tag -a "$tag" -m "schwifty $new"
  git push -q --atomic "$REMOTE" "HEAD:refs/heads/$BASE" "refs/tags/$tag"
  pushed=1
  gh release create "$tag" --notes "Date din schwifty $new" ||
    die "pushed $tag but gh release create failed; create the release by hand"
  log "released $tag with the data of schwifty $new"
  exit 0
fi

# Otherwise a human ports the change: open a pull request. The body is built
# before anything is pushed, so a failure here leaves no orphan branch.
body="$tmp/body.md"
{
  echo "schwifty $old → $new. Data and corpus are updated on this branch; no tag was made."
  echo
  echo "Pins (tools/pins.env, not changed by the sync): Python ${PYTHON:-?}, pycountry ${PYCOUNTRY:-?}."
  echo
  if [ "$reuse_branch" -eq 1 ]; then
    echo "Reopened from the existing branch \`$branch_name\` (left unchanged; the sections below are from a fresh run)."
    echo
  fi
  if [ "${#changed[@]}" -gt 0 ]; then
    echo "### Changed Python files"
    echo
    printf -- '- `%s`\n' "${changed[@]}"
    echo
  fi
  if [ "$tables_changed" -eq 1 ]; then
    echo "### Python reference tables changed"
    echo
    echo "\`$TABLES\` differs after \`tools/pyref/gen.sh\`."
    echo
  fi
  if [ "$tests_ok" -eq 0 ]; then
    echo "### Tests failed"
    echo
    echo '```'
    text_cut tail "$TESTS_LIMIT" "$tmp/tests.out"
    echo
    echo '```'
    echo
  fi
  if [ -s "$tmp/code.diff" ]; then
    size="$(text_len "$tmp/code.diff")"
    echo "### Diff of the Python code"
    echo
    echo '```diff'
    text_cut head "$DIFF_LIMIT" "$tmp/code.diff"
    echo
    echo '```'
    if [ "$size" -gt "$DIFF_LIMIT" ]; then
      echo
      echo "(diff truncated at $DIFF_LIMIT of $size characters)"
    fi
  fi
} >"$body"

if [ "$reuse_branch" -eq 1 ]; then
  git reset -q --hard "$start_sha"
  git clean -fdq -- data testdata internal/pyref
else
  branch="$branch_name"
  git checkout -q -b "$branch"
  git commit -q -m "schwifty $new: date actualizate, cod de portat"
  git push -q "$REMOTE" "refs/heads/$branch:refs/heads/$branch"
  pushed=1
fi

gh label create needs-port --color D93F0B \
  --description "schwifty changed code that has to be ported" >/dev/null 2>&1 || true
url="$(gh pr create --base "$BASE" --head "$branch_name" --label needs-port \
  --title "schwifty $new: de portat" --body-file "$body")" || die "gh pr create failed"
log "opened $url"
git checkout -q "$start_ref"
exit 10
