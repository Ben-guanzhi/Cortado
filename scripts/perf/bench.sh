#!/bin/sh
# bench.sh — Cortado performance budget runner.
# Advisory by design: budget misses print WARN and never fail this script.
# Non-zero exit only when the measurement infrastructure itself fails
# (build, go test, temp-file setup). Run from the repository root or anywhere.
set -eu

SCRIPT_DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
ROOT=$(CDPATH= cd -- "$SCRIPT_DIR/../.." && pwd)
BINARY="$ROOT/dist-bench/gide"
BUDGETS="$ROOT/docs/perf-budgets.json"
WITH_LARGE=0
for arg in "$@"; do
  case "$arg" in
    --large) WITH_LARGE=1 ;;
    *) printf 'unknown argument: %s\n' "$arg" >&2; exit 2 ;;
  esac
done

# get_num <budgetId> <jsonKey> — pull a number out of the flat perf-budgets.json.
get_num() {
  awk -v id="$1" -v key="$2" '
    $0 ~ "\"id\": \"" id "\"" { found = 1; next }
    found && $0 ~ "\"" key "\":" {
      if (match($0, /[0-9]+/)) { print substr($0, RSTART, RLENGTH); exit }
    }
  ' "$BUDGETS"
}

median() {
  sort -n "$1" | awk '{a[NR]=$1} END{if(NR==0) exit 1; m=(NR%2)?a[(NR+1)/2]:(a[NR/2]+a[NR/2+1])/2; printf "%.0f", m}'
}

check() { # check <id> <measured> <budget>
  if [ -n "$2" ] && [ -n "$3" ]; then
    if awk -v m="$2" -v b="$3" 'BEGIN{exit !(m <= b)}'; then
      printf '  PASS %-18s %6s (budget <= %s)\n' "$1" "$2" "$3"
    else
      printf '  WARN %-18s %6s (budget <= %s)\n' "$1" "$2" "$3"
    fi
  else
    printf '  SKIP %-18s %6s (budget <= %s)\n' "$1" "${2:-n/a}" "${3:-n/a}"
  fi
}

printf '== Cortado perf bench ==\n'

# 1. Build (release-like flags, host platform).
printf '[1/5] build\n'
( cd "$ROOT" && CGO_ENABLED=1 go build -trimpath -ldflags='-s -w' -o "$BINARY" ./cmd/gide )

# 2. Binary size.
printf '[2/5] binary size\n'
size=$(wc -c < "$BINARY")
check "binary-size" "$size" "$(get_num binary-size value)"

# 3. Cold start (process boot via -version, median of 10).
# Timing uses the shell's own `date +%s%N` rather than perl's system(): on
# Windows git-bash, MSYS perl's system() fails to actually exec the binary
# when invoked from a POSIX sh script (rc=256, ~0 ms measured), collapsing
# the metric to noise. `date +%s%N` works on both Linux (GNU coreutils) and
# MSYS, and measures the real process spawn + boot. The binary path is
# normalized to a forward-slash absolute form when cygpath is available, so
# the OS can resolve it regardless of how ROOT was derived.
printf '[3/5] cold start\n'
if command -v date >/dev/null 2>&1 && date +%s%N >/dev/null 2>&1; then
  BIN="$BINARY"
  if command -v cygpath >/dev/null 2>&1; then
    ABS="$(CDPATH= cd -- "$(dirname -- "$BINARY")" && pwd)/$(basename -- "$BINARY")"
    BIN=$(cygpath -m "$ABS" 2>/dev/null || printf '%s' "$BINARY")
  fi
  times=$ROOT/.bench-times
  : > "$times"
  i=0
  while [ "$i" -lt 10 ]; do
    t0=$(date +%s%N)
    "$BIN" -version >/dev/null 2>&1
    t1=$(date +%s%N)
    printf '%s\n' $(( (t1 - t0) / 1000000 )) >> "$times"
    i=$((i+1))
  done
  cold=$(median "$times")
  rm -f "$times"
  check "cold-start" "$cold" "$(get_num cold-start value)"
else
  check "cold-start" "" ""
fi

# 4. First frame (existing smoke test, measured, not asserted here).
printf '[4/5] first frame\n'
ff=$(cd "$ROOT" && GOWORK=off go test -count=1 -run '^TestIDEFirstFrameUnder300ms$' \
  -v ./internal/ui 2>&1 | sed -n 's/^--- PASS: TestIDEFirstFrameUnder300ms (\([0-9.]\+\)s).*/\1/p' | head -n1)
if [ -n "$ff" ]; then
  ff_ms=$(printf '%.0f' "$ff" 2>/dev/null || printf '%s' "$ff")
  check "first-frame" "$ff_ms" "$(get_num first-frame value)"
else
  printf '  SKIP first-frame (test did not report an elapsed time)\n'
fi

# 5. Memory (pty + GNU time; Linux measurement, elsewhere reported as SKIP).
printf '[5/5] memory\n'
if [ -x /usr/bin/time ] && command -v script >/dev/null 2>&1; then
  project=$(mktemp -d)
  trap 'rm -rf "$project"' EXIT INT TERM
  if [ "$WITH_LARGE" -eq 1 ]; then
    dd if=/dev/zero of="$project/huge.bin" bs=1M count=1024
    label="large-file-memory"
  else
    label="steady-memory"
  fi
  rss=$(cd "$project" && /usr/bin/time -v script -qec "$BINARY ." /dev/null 2>&1 \
    | sed -n 's/.*Maximum resident set size (kbytes): *\([0-9]*\).*/\1/p' | head -n1 || true)
  if [ -n "$rss" ]; then
    rss_mb=$((rss / 1024))
    check "$label" "$rss_mb" "$(get_num "$label" value)"
  else
    printf '  SKIP %s (GNU time did not report RSS on this platform)\n' "$label"
  fi
else
  printf '  SKIP steady-memory (requires /usr/bin/time -v + script; Linux measurement)\n'
  if [ "$WITH_LARGE" -eq 1 ]; then
    printf '  SKIP large-file-memory (requires /usr/bin/time -v + script; Linux measurement)\n'
  fi
fi

printf '== done: budgets are advisory; WARN entries need an explanation in the PR ==\n'