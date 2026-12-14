#!/usr/bin/env bash
# Boundary lint: enforces the layering rules that go vet cannot check.
#   1. internal/editor-core (pure editor logic) must not import any view or
#      widget package: no tview, no tcell, no gide/internal/ui except the
#      theme Token vocabulary.
#   2. internal/ui/editor must keep view coupling inside view.go; every other
#      file is logic/coordination and must not import tview/tcell.
# Fails the build on violation.
set -euo pipefail
cd "$(dirname "$0")/.."

fail=0
report() {
  echo "boundary lint: $1" >&2
  fail=1
}

# Rule 1: editor-core purity.
while IFS= read -r line; do
  report "editor-core imports a view package: $line"
done < <(grep -rn '"github.com/rivo/tview\|"github.com/gdamore/tcell\|gide/internal/ui/' internal/editor-core --include='*.go' \
  | grep -v '"gide/internal/ui/theme"' || true)

# Rule 2: editor view coupling confined to view.go. Test files exercise the
# real widgets and are exempt; production files are not.
while IFS= read -r line; do
  report "editor logic file imports a view package: $line"
done < <(grep -rn '"github.com/rivo/tview\|"github.com/gdamore/tcell' internal/ui/editor --include='*.go' \
  | grep -v 'view.go:' | grep -v '_test.go:' || true)

if [ "$fail" -ne 0 ]; then
  exit 1
fi
echo "boundary lint: ok"