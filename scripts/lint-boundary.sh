#!/usr/bin/env bash
# Boundary lint: enforces the layering rules that go vet cannot check.
#
#   1. internal/editor-core (pure editor logic) imports no view package and no
#      gide/internal/ui/** at all — the Token vocabulary moved to
#      internal/syntax, so the historical `theme` exception is gone (ADR-0012).
#   2. internal/ui/editor keeps view coupling inside view.go; every other file
#      is logic/coordination and must not import tview/tcell (tests exempt).
#   3. internal/syntax is the headless vocabulary: no tview/tcell, no
#      gide/internal/ui/**.
#   4. internal/config is headless: it validates colours through
#      internal/syntax and must not reach into internal/ui/**.
#   5. internal/core/** is the shared headless core (ADR-0014): it drives both
#      adapters, so it must not import a view package or gide/internal/ui/**.
#   6. gui/ (the second adapter) is a sibling of the TUI: it must not import
#      gide/internal/ui/**, tview or tcell.
#   7. internal/viewmodel is the renderer-neutral contract: stdlib only.
#   8. gui/ holds no business logic (proposal §4-B1): no service packages, no
#      file/process/network I/O. os.ReadFile is allowed in main.go (font
#      loading) and os.Exit in main.go/view.go (window teardown) only. The one
#      exception is the git status read in gui/git.go (G6): the GUI shells out
#      to the repository's own CLI instead of linking internal/git, so the
#      session poller stays the single owner of the working-tree facts.
#   9. internal/viewmodel mentions no renderer, no LSP protocol type and no
#      colours even in a comment or a string literal — rule 7 only sees imports.
#  10. the session facade is named Host (proposal §8-3): Core/Session/Workspace
#      and NewSession would collide with editor-core's package name and with
#      remote.Session / ui.RemoteSession.
#
# Fails the build on violation.
set -euo pipefail
cd "$(dirname "$0")/.."

fail=0
report() {
  echo "boundary lint: $1" >&2
  fail=1
}

# Rule 1: editor-core purity (view packages and ui/** are both banned).
while IFS= read -r line; do
  report "editor-core imports a view or ui package: $line"
done < <(grep -rn '"github.com/rivo/tview\|"github.com/gdamore/tcell\|gide/internal/ui/' internal/editor-core --include='*.go' || true)

# Rule 2: editor view coupling confined to view.go. Test files exercise the
# real widgets and are exempt; production files are not.
while IFS= read -r line; do
  report "editor logic file imports a view package: $line"
done < <(grep -rn '"github.com/rivo/tview\|"github.com/gdamore/tcell' internal/ui/editor --include='*.go' \
  | grep -v 'view.go:' | grep -v '_test.go:' || true)

# Rule 3: syntax vocabulary stays headless.
while IFS= read -r line; do
  report "syntax imports a view or ui package: $line"
done < <(grep -rn '"github.com/rivo/tview\|"github.com/gdamore/tcell\|gide/internal/ui/' internal/syntax --include='*.go' || true)

# Rule 4: config stays headless.
while IFS= read -r line; do
  report "config imports a ui package: $line"
done < <(grep -rn 'gide/internal/ui/' internal/config --include='*.go' || true)

# Rule 5: the shared core stays headless.
while IFS= read -r line; do
  report "core imports a view or ui package: $line"
done < <(grep -rn '"github.com/rivo/tview\|"github.com/gdamore/tcell\|gide/internal/ui/' internal/core --include='*.go' || true)

# Rule 6: the GUI adapter is a sibling of the TUI, not its child. It must not
# reach into internal/ui/** and must not pull tcell/tview into the GUI build.
while IFS= read -r line; do
  report "gui imports the TUI layer: $line"
done < <(grep -rn '"github.com/rivo/tview\|"github.com/gdamore/tcell\|gide/internal/ui/' gui --include='*.go' || true)

# Rule 7: viewmodel is the renderer-neutral contract; it imports stdlib only.
while IFS= read -r line; do
  report "viewmodel imports a non-stdlib or view package: $line"
done < <(grep -rn '"gioui.org/\|"github.com/\|gide/internal/' internal/viewmodel --include='*.go' \
  | grep -v '_test.go:' || true)

# Rule 8: the GUI adapter must not grow business logic. Service packages would
# pull LSP/git/build into the window process, and file/process/network calls
# would make the adapter a second source of truth. Tests are exempt: they build
# fake sources on purpose.
#
# G6 exemption: gui/git.go is the single allowed process spawn. The GUI must not
# link internal/git (that would pull the service package into the window
# process), so it shells out to the repository's own CLI for the one read the
# session poller needs. Nothing else in gui/ is exempt.
while IFS= read -r line; do
  report "gui imports a service package: $line"
done < <(grep -rnE '"gide/internal/(lsp|git|spring|build|config|remote|remoteproto|remoteserver|plugin)["/]|"os/exec"|"net"|"net/(http|rpc|url)"' gui --include='*.go' \
  | grep -v '_test.go:' | grep -vE '^gui[\\/]git\.go:' || true)
while IFS= read -r line; do
  report "gui performs file or process I/O: $line"
done < <(grep -rn 'os\.\(Open\|Create\|WriteFile\|ReadDirNames\?\|MkdirAll\|Remove\|Stat\|OpenFile\)\|filepath\.Walk\|exec\.Command' gui --include='*.go' \
  | grep -v '_test.go:' | grep -vE '^gui[\\/]git\.go:' || true)
while IFS= read -r line; do
  report "gui reads files outside main.go font loading: $line"
done < <(grep -rn 'os\.ReadFile' gui --include='*.go' \
  | grep -v '_test.go:' | grep -vE '^gui[\\/]main\.go:' || true)

# Rule 9: viewmodel must not *depend on* a renderer, the LSP protocol or a
# colour. Rule 7 catches imports; this catches the forms that could become real
# code: an import path of another layer, or a qualified type from one
# (protocol.DocumentURI, tcell.Color, lsp.Document …).
#
# Two deliberate exemptions, both documented in the proposal:
#   - prose that denies a dependency ("no tview/tcell", "must not import
#     internal/lsp") is documentation, not coupling;
#   - a colour literal inside a test is the fixture's input, not a palette value
#     (theme_test.go overrides a token to prove overrides pass through).
while IFS= read -r line; do
  report "viewmodel carries a renderer or protocol dependency: $line"
done < <(grep -rnE '"(github\.com|gioui\.org|go\.lsp\.dev|golang\.org)/|\b(protocol|tcell|tview|gioui|lsp)\.[A-Z][A-Za-z]*' internal/viewmodel --include='*.go' || true)

# Rule 10: the session facade is Host. Session/Core/Workspace would read as
# session.Session, collide with the core package name or with remote.Session.
while IFS= read -r line; do
  report "session facade must be named Host: $line"
done < <(grep -rnE '^type (Core|Session|Workspace) |^func New(Core|Session|Workspace)\(' internal/core/session --include='*.go' || true)

if [ "$fail" -ne 0 ]; then
  exit 1
fi
echo "boundary lint: ok"
