#!/usr/bin/env bash
# Usage: sync.sh                    prepare and publish in one go (local use)
#        sync.sh prepare <outdir>   read-only half: writes <outdir>
#        sync.sh publish <outdir>   write half: applies <outdir>
# Run from the repository, on main, level with the remote.
#
# Syncs the module with the newest schwifty release on PyPI, in two halves so
# that the code downloaded from PyPI never runs next to a write token (the
# sync workflow runs them as two jobs):
#
# prepare runs the third-party code (the schwifty wheel, uv, Python, the
#   corpus and table generators) and needs no credentials: it finds the newest
#   final, not yanked schwifty release, downloads and verifies both wheels
#   (tools/sync/fetch.sh), replaces data/, regenerates the corpus and the
#   reference tables, runs the tests and decides. It writes to <outdir>:
#     meta           format=1, kind=nothing|release|port, version=, base=
#     changes.patch  binary git diff of data/, testdata/, SCHWIFTY_VERSION and
#                    internal/pyref/tables.go (release and port only)
#     body.md        the pull request body (release and port only)
#   and leaves the worktree as it found it. kind is release when only data
#   changed and the tests pass, port when schwifty's Python code changed, the
#   regenerated Python reference tables changed or the tests failed.
#   exit 0 when <outdir> is written, other on error.
#
# publish runs no Python, uv or other downloaded code: only git, jq, gh and
#   the Go tests of this repository. It treats <outdir> as untrusted: the meta
#   file must hold exactly the expected keys, the version must look like
#   schwifty's YYYY.M.N and be newer than SCHWIFTY_VERSION, base must be the
#   checked out main, and the patch may only touch the paths prepare writes
#   (regular files, tables.go only for port), with SCHWIFTY_VERSION set to the
#   version. Then:
#   exit 0   nothing to do, or a data only release: committed on main, tagged
#            with the next patch version, released (after the tests pass
#            again). Every run first creates the GitHub release of any of the
#            newest stable tags that lacks one (a gh release create that
#            failed after the push).
#   exit 10  a pull request with the label needs-port was opened (or one is
#            already open) for the new version; a human ports the change and
#            merges it. A sync/schwifty-<version> branch left without an open
#            pull request (one closed unmerged) gets a new pull request if it
#            carries that version; delete the branch to have it rebuilt.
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

self="${BASH_SOURCE[0]}"
usage() {
  echo "usage: $0 [prepare <outdir> | publish <outdir>]" >&2
  exit 2
}
mode=all
if [ "$#" -gt 0 ]; then
  [ "$#" -eq 2 ] || usage
  case "$1" in prepare | publish) mode="$1" ;; *) usage ;; esac
  OUT="$2"
fi

if [ "$mode" = all ]; then
  out="$(mktemp -d)"
  rc=0
  bash "$self" prepare "$out" || rc=$?
  if [ "$rc" -eq 0 ]; then
    bash "$self" publish "$out" || rc=$?
  elif [ "$rc" -eq 10 ]; then
    rc=1 # prepare never means "pull request"
  fi
  rm -rf "$out"
  exit "$rc"
fi

ROOT="$(git rev-parse --show-toplevel)"
cd "$ROOT"
here="$(cd "$(dirname "$self")" && pwd)"

PYPI_URL="${PYPI_URL:-https://pypi.org/pypi/schwifty/json}"
FETCH="${FETCH:-$here/fetch.sh}"
REGEN="${REGEN:-bash tools/parity/gen.sh && bash tools/pyref/gen.sh}"
GOTEST="${GOTEST:-go test ./...}"
REMOTE="${REMOTE:-origin}"
BASE=main
REGISTRIES=(bank_registry iban_registry scl_registry)
TABLES=internal/pyref/tables.go
CORPUS=testdata/parity.json.gz
DIFF_LIMIT="${DIFF_LIMIT:-60000}" # characters of the diff in the PR body
TESTS_LIMIT=4000                  # trailing characters of the test output
FIRST_RELEASE=v0.1.0              # released by hand with its own notes
REPAIR_LIMIT=10                   # newest stable tags checked for a release
# schwifty's versions (calendar versioning); they end up in branch names,
# commit messages, tags' release notes and paths.
VERSION_RE='^([0-9]{4})\.([0-9]{1,2})\.([0-9]+)$'
TAG_RE='^v([0-9]+)\.([0-9]+)\.([0-9]+)$'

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
# shellcheck source=../pins.env
[ -f tools/pins.env ] && . tools/pins.env

# Commits and tags go to main and branches start from it, so run only on a
# checkout that is exactly the remote's main.
git fetch -q --tags "$REMOTE" "+refs/heads/$BASE:refs/remotes/$REMOTE/$BASE"
[ "$(git rev-parse HEAD)" = "$(git rev-parse "refs/remotes/$REMOTE/$BASE")" ] ||
  die "HEAD ($start_ref) is not $REMOTE/$BASE; run the sync on an up-to-date $BASE"

old="$(tr -d '[:space:]' <SCHWIFTY_VERSION)"
[[ "$old" =~ $VERSION_RE ]] || die "unexpected SCHWIFTY_VERSION '$old'"

# ---------------------------------------------------------------------------
# prepare
# ---------------------------------------------------------------------------
prepare() {
  for tool in curl jq diff uv; do
    command -v "$tool" >/dev/null || die "missing tool: $tool"
  done
  mkdir -p "$OUT"
  OUT="$(cd "$OUT" && pwd -P)"
  case "$OUT/" in "$(pwd -P)/"*) die "the output directory must be outside the repository" ;; esac
  [ -z "$(ls -A "$OUT")" ] || die "the output directory $OUT is not empty"

  # text_cut head|tail <chars> <file>: the first or last <chars> characters of
  # a UTF-8 file, cut at a character boundary (invalid bytes become U+FFFD).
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
  write_meta() { # kind version
    printf 'format=1\nkind=%s\nversion=%s\nbase=%s\n' "$1" "$2" "$start_sha" >"$OUT/meta"
  }

  curl -fsSL --max-time 60 --retry 3 -o "$tmp/pypi.json" "$PYPI_URL" || die "cannot read $PYPI_URL"
  # The newest final release that is not yanked (PEP 440, PEP 592: a release
  # counts as yanked when all its files are), and what PyPI says about ours.
  # Prints: newest, newer|equal|older, the state of ours
  # (present|yanked|missing) and the yank reason, one per line.
  uv run --quiet --no-project --with packaging python -I -c '
import json, re, sys
from packaging.version import InvalidVersion, Version
data = json.load(open(sys.argv[1], encoding="utf-8"))
old = sys.argv[2]
releases = data.get("releases")
if not isinstance(releases, dict):
    sys.exit("no releases in the PyPI JSON")
best = None
for key, files in releases.items():
    try:
        v = Version(key)
    except InvalidVersion:
        print(f"sync: skipping the invalid version {key[:40]!r}", file=sys.stderr)
        continue
    if not files:
        continue
    if all(f.get("yanked") for f in files):
        print(f"sync: skipping the yanked release {key}", file=sys.stderr)
        continue
    if v.is_prerelease or v.is_devrelease:
        print(f"sync: skipping the pre-release {key}", file=sys.stderr)
        continue
    if best is None or v > best[0]:
        best = (v, key)
if best is None:
    sys.exit("no final release that is not yanked")
ours = releases.get(old)
if not ours:
    state, reason = "missing", ""
elif all(f.get("yanked") for f in ours):
    state = "yanked"
    reason = next((f.get("yanked_reason") or "" for f in ours if f.get("yanked_reason")), "")
else:
    state, reason = "present", ""
cmp = "newer" if best[0] > Version(old) else "equal" if best[0] == Version(old) else "older"
reason = re.sub(r"[^A-Za-z0-9 .,;()/_+-]", " ", str(reason))[:200].strip() or "no reason given"
print(best[1], cmp, state, reason, sep="\n")
' "$tmp/pypi.json" "$old" >"$tmp/versions" || die "cannot read the releases in $PYPI_URL"
  {
    IFS= read -r new
    IFS= read -r cmp
    IFS= read -r state
    IFS= read -r reason
  } <"$tmp/versions"
  [[ "$new" =~ $VERSION_RE ]] || die "unexpected version string '$new'"

  case "$cmp" in
  equal)
    log "nothing to do: schwifty $old is the newest release"
    write_meta nothing "$old"
    return 0
    ;;
  newer) ;;
  *)
    if [ "$state" = yanked ]; then
      echo "::warning title=schwifty $old yanked::schwifty $old was yanked on PyPI ($reason); keeping its data until a newer release"
      log "schwifty $old was yanked ($reason); the newest release is $new; nothing to do"
      write_meta nothing "$old"
      return 0
    fi
    die "PyPI's newest schwifty $new is not newer than $old"
    ;;
  esac
  log "schwifty $old -> $new"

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
  # One unified diff per file, with stable labels (no temporary paths or
  # times). An added or removed file is diffed against /dev/null.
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

  kind=port
  if [ "${#changed[@]}" -eq 0 ] && [ "$tables_changed" -eq 0 ] && [ "$tests_ok" -eq 1 ]; then
    kind=release
  fi

  # The pull request body, used for port and for a release that publish turns
  # into a pull request (an existing sync branch).
  {
    echo "schwifty $old → $new. Data and corpus are updated on this branch; no tag was made."
    echo
    echo "Pins (tools/pins.env, not changed by the sync): Python ${PYTHON:-?}, pycountry ${PYCOUNTRY:-?}."
    echo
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
  } >"$OUT/body.md"

  git diff --cached --binary --full-index --no-renames HEAD >"$OUT/changes.patch"
  write_meta "$kind" "$new"
  # Leave the worktree as it was: publish applies the patch.
  git reset -q --hard "$start_sha"
  git clean -fdq -- data testdata internal/pyref
  log "prepared $kind for schwifty $new"
}

# ---------------------------------------------------------------------------
# publish
# ---------------------------------------------------------------------------

# repair_releases: creates the GitHub release of each of the newest
# REPAIR_LIMIT stable tags (vX.Y.Z, pre-releases ignored) that has none, e.g.
# after a gh release create that failed once the tag was pushed.
repair_releases() {
  local t view tag_version
  git tag -l 'v*' --sort=-v:refname | grep -E "$TAG_RE" | head -n "$REPAIR_LIMIT" >"$tmp/tags" || true
  while IFS= read -r t; do
    [ "$t" != "$FIRST_RELEASE" ] || continue
    if view="$(gh release view "$t" --json tagName 2>&1)"; then
      continue
    fi
    grep -qi "not found" <<<"$view" || die "gh release view $t failed: $view"
    tag_version="$(git show "$t:SCHWIFTY_VERSION" | tr -d '[:space:]')"
    [[ "$tag_version" =~ $VERSION_RE ]] || die "unexpected SCHWIFTY_VERSION '$tag_version' in $t"
    gh release create "$t" --verify-tag --notes "Date din schwifty $tag_version" >/dev/null ||
      die "gh release create $t failed"
    log "created the missing release $t (schwifty $tag_version)"
  done <"$tmp/tags"
}

# version_newer a b: a > b, both matching VERSION_RE.
version_newer() {
  local a1 a2 a3 b1 b2 b3
  [[ "$1" =~ $VERSION_RE ]] && a1=$((10#${BASH_REMATCH[1]})) a2=$((10#${BASH_REMATCH[2]})) a3=$((10#${BASH_REMATCH[3]}))
  [[ "$2" =~ $VERSION_RE ]] && b1=$((10#${BASH_REMATCH[1]})) b2=$((10#${BASH_REMATCH[2]})) b3=$((10#${BASH_REMATCH[3]}))
  [ "$a1" -gt "$b1" ] || { [ "$a1" -eq "$b1" ] && { [ "$a2" -gt "$b2" ] || { [ "$a2" -eq "$b2" ] && [ "$a3" -gt "$b3" ]; }; }; }
}

# read_meta: parses $OUT/meta strictly (never sourced) into kind, new, base.
read_meta() {
  local line key seen=" "
  kind="" new="" base="" format=""
  [ -f "$OUT/meta" ] && [ ! -L "$OUT/meta" ] || die "no meta file in $OUT"
  [ "$(wc -c <"$OUT/meta")" -le 512 ] || die "the meta file is too large"
  while IFS= read -r line || [ -n "$line" ]; do
    [[ "$line" =~ ^(format|kind|version|base)=([0-9A-Za-z.]*)$ ]] || die "unexpected line in the meta file: '${line:0:80}'"
    key="${BASH_REMATCH[1]}"
    case "$seen" in *" $key "*) die "duplicate $key in the meta file" ;; esac
    seen="$seen$key "
    case "$key" in
    format) format="${BASH_REMATCH[2]}" ;;
    kind) kind="${BASH_REMATCH[2]}" ;;
    version) new="${BASH_REMATCH[2]}" ;;
    base) base="${BASH_REMATCH[2]}" ;;
    esac
  done <"$OUT/meta"
  [ "$format" = 1 ] || die "unsupported meta format '$format'"
  case "$kind" in nothing | release | port) ;; *) die "unexpected kind '$kind'" ;; esac
  [[ "$new" =~ $VERSION_RE ]] || die "unexpected version '$new'"
  [[ "$base" =~ ^[0-9a-f]{40}$ ]] && [ "$base" = "$start_sha" ] ||
    die "prepared on '$base', not on the checked out $BASE ($start_sha)"
}

# check_patch: the staged changes (after git apply --index) may only be
# regular files at the paths prepare writes, and SCHWIFTY_VERSION must be the
# prepared version.
check_patch() {
  local info path status omode nmode allowed n=0 version_changed=0
  local data_re='^data/(bank_registry|iban_registry|scl_registry)/([A-Za-z0-9_][A-Za-z0-9_.-]*/)*[A-Za-z0-9_][A-Za-z0-9_.-]*\.json$'
  git diff --quiet || die "the patch left unstaged changes"
  [ -z "$(git ls-files --others --exclude-standard)" ] || die "the patch left untracked files"
  git diff --cached --no-renames --raw -z HEAD >"$tmp/raw"
  while IFS= read -r -d '' info && IFS= read -r -d '' path; do
    n=$((n + 1))
    # :<old mode> <new mode> <old sha> <new sha> <status>
    read -r omode nmode _ _ status <<<"${info#:}"
    case "$status" in A | M | D) ;; *) die "unexpected change '$status' of $path" ;; esac
    { [ "$omode" = 100644 ] || [ "$omode" = 000000 ]; } && { [ "$nmode" = 100644 ] || [ "$nmode" = 000000 ]; } ||
      die "$path is not a regular non-executable file (mode $omode -> $nmode)"
    allowed=0
    case "$path" in
    SCHWIFTY_VERSION) [ "$status" = M ] && allowed=1 version_changed=1 ;;
    "$CORPUS") [ "$status" != D ] && allowed=1 ;;
    "$TABLES") [ "$kind" = port ] && [ "$status" = M ] && allowed=1 ;;
    *) [[ "$path" =~ $data_re ]] && allowed=1 ;;
    esac
    [ "$allowed" -eq 1 ] || die "the $kind patch may not change $path ($status)"
  done <"$tmp/raw"
  [ "$n" -gt 0 ] || die "the patch changes nothing"
  [ "$version_changed" -eq 1 ] && [ "$(cat SCHWIFTY_VERSION)" = "$new" ] ||
    die "the patch does not set SCHWIFTY_VERSION to $new"
}

publish() {
  for tool in jq gh; do
    command -v "$tool" >/dev/null || die "missing tool: $tool"
  done
  [ -d "$OUT" ] || die "no directory $OUT"
  read_meta
  repair_releases

  if [ "$kind" = nothing ]; then
    [ "$new" = "$old" ] || die "kind nothing for schwifty $new, but SCHWIFTY_VERSION is $old"
    log "nothing to do (schwifty $old)"
    exit 0
  fi
  version_newer "$new" "$old" || die "schwifty $new is not newer than $old"
  local patch="$OUT/changes.patch" body="$OUT/body.md"
  [ -f "$patch" ] && [ ! -L "$patch" ] || die "no changes.patch in $OUT"
  [ -f "$body" ] && [ ! -L "$body" ] || die "no body.md in $OUT"
  [ "$(wc -c <"$body")" -le 200000 ] || die "body.md is too large"
  log "publishing $kind for schwifty $old -> $new"

  branch_name="sync/schwifty-$new"
  local prs
  prs="$(gh pr list --head "$branch_name" --state open --json number,url)" || die "gh pr list failed"
  if [ "$(jq length <<<"$prs")" -gt 0 ]; then
    log "a pull request for schwifty $new is already open: $(jq -r '.[0].url' <<<"$prs")"
    exit 10
  fi
  # A branch without an open pull request (closed unmerged, or gh pr create
  # failed): reopen a pull request from it if it carries this version.
  if git ls-remote --exit-code -q --heads "$REMOTE" "$branch_name" >/dev/null; then
    git fetch -q "$REMOTE" "+refs/heads/$branch_name:refs/remotes/$REMOTE/$branch_name"
    local branch_version
    branch_version="$(git show "refs/remotes/$REMOTE/$branch_name:SCHWIFTY_VERSION" 2>/dev/null | tr -d '[:space:]')"
    if [ "$branch_version" != "$new" ]; then
      die "branch $branch_name on $REMOTE has SCHWIFTY_VERSION '$branch_version', not $new, and no open pull request; delete it"
    fi
    log "branch $branch_name exists without an open pull request; opening one from it"
    {
      echo "Reopened from the existing branch \`$branch_name\` (left unchanged; the sections below are from a fresh run)."
      echo
      cat "$body"
    } >"$tmp/body.md"
    open_pr "$tmp/body.md"
  fi

  # Refuse anything that would not apply cleanly, symlinks, submodules,
  # renames and copies before touching the worktree; check_patch then checks
  # the result path by path.
  git apply --check --index "$patch" 2>"$tmp/apply.err" || die "the patch does not apply: $(head -3 "$tmp/apply.err")"
  git apply --summary "$patch" >"$tmp/summary"
  if grep -E -q 'mode 120000|mode 160000|mode 100755|rename |copy |mode change' "$tmp/summary"; then
    die "the patch has a symlink, submodule, executable, rename or copy"
  fi
  git apply --index "$patch"
  check_patch

  if [ "$kind" = release ]; then
    log "running the tests"
    if ! bash -c "$GOTEST" >"$tmp/tests.out" 2>&1; then
      # The output may quote the (untrusted) data: no workflow commands.
      local stop
      stop="$(od -An -N16 -tx1 /dev/urandom | tr -d ' \n')"
      echo "::stop-commands::$stop"
      tail -c 4000 "$tmp/tests.out"
      echo "::$stop::"
      die "prepare said release, but the tests fail on the patched tree"
    fi
    local last
    last="$(git tag -l 'v*' --sort=-v:refname | grep -E "$TAG_RE" | head -1 || true)"
    [[ "$last" =~ $TAG_RE ]] || die "no vX.Y.Z tag to increment (found '$last')"
    tag="v${BASH_REMATCH[1]}.${BASH_REMATCH[2]}.$((BASH_REMATCH[3] + 1))"
    git commit -q -m "schwifty $new: date actualizate"
    git tag -a "$tag" -m "schwifty $new"
    git push -q --atomic "$REMOTE" "HEAD:refs/heads/$BASE" "refs/tags/$tag"
    pushed=1
    gh release create "$tag" --verify-tag --notes "Date din schwifty $new" ||
      die "pushed $tag but gh release create failed; the next run creates it"
    log "released $tag with the data of schwifty $new"
    exit 0
  fi

  branch="$branch_name"
  git checkout -q -b "$branch"
  git commit -q -m "schwifty $new: date actualizate, cod de portat"
  git push -q "$REMOTE" "refs/heads/$branch:refs/heads/$branch"
  pushed=1
  open_pr "$body"
}

# open_pr <body file>: opens the needs-port pull request from branch_name.
open_pr() {
  gh label create needs-port --color D93F0B \
    --description "schwifty changed code that has to be ported" >/dev/null 2>&1 || true
  local url
  url="$(gh pr create --base "$BASE" --head "$branch_name" --label needs-port \
    --title "schwifty $new: de portat" --body-file "$1")" || die "gh pr create failed"
  log "opened $url"
  git checkout -q "$start_ref"
  exit 10
}

"$mode"
exit 0
