# Cortado (gide)

A lightweight, keyboard-first IDE for **Spring Boot** development — a single Go
binary that boots in a terminal, runs a real editor with tree-sitter syntax
highlighting, and drives the Eclipse JDT-LS and Spring Boot language servers
in the background. No Electron, no Java process inside the IDE itself.

> **Cortado** = the product name; **gide** = the binary and Go module name.

## Why

IntelliJ IDEA does Spring Boot well but is heavy; VS Code needs an extension
festival; vim/neovim need assembly. Cortado keeps the single-binary promise:
one executable, one terminal, startup under 300 ms to the first frame.

## Features

| Area | Capabilities |
| --- | --- |
| Editor | Multi-tab editing, undo/redo, find & replace, multiple selection, tree-sitter highlighting for Java / YAML / Properties / XML, gutter diagnostics, Search Everywhere quick box (files / symbols / actions, Ctrl+E) |
| Code intelligence | JDT-LS (completion, definition, references, diagnostics) + Spring Boot language server, bridged over LSP stdio; mounted on demand only for Java projects (ADR-0005) |
| Spring Boot | Project detection, `application.yml`/`properties` navigation, run configs stored in the config JSON, runner with hot reload |
| Git | Status in the sidebar and status bar, commit / push / pull via go-git, staging and history views; stash (Ctrl+Shift+S / manager Ctrl+Shift+D), commit graph (Ctrl+Shift+H) and linked worktrees (Ctrl+Shift+W), all in pure go-git plumbing |
| Terminal | Integrated terminal started at the project root |
| Configuration | Themes, per-action keymap overrides, recent projects — persisted as JSON |
| Extensibility | LSP servers are external processes; editor core is a view-free package (`internal/editor-core`) behind the `ui.App` interface for future renderers; MCP tool registry `.gide/mcp.json` (read-only, stdio servers, `gide mcp list\|validate`); process-external plugin runtime (P4-2, ADR-0011): registry `.gide/extensions.json` spawns stdio JSON-RPC sidecars contributing commands to Search Everywhere (`gide plugin list\|validate`); self-update from an Ed25519-signed release channel (`gide update [--check]`) |
| Frontends | Headless core (`internal/core/**` + `internal/viewmodel`) with two thin adapters (ADR-0012/0013): the TUI (`gide`, default, full feature set) and a read-only Gio GUI preview (`gide-gui`, nested module, real session — file tree, document, viewport, status, git markers; no editing/LSP client yet) |

## Remote development

`gide --remote PROJECT` opens a remote project: the desktop UI stays local
while the file tree, Git, and the language server (JDT-LS, Java stays on the
remote side — zero local Java) run inside a `gide server PROJECT` child
process over the newline-delimited JSON-RPC protocol v0.1
([docs/spec/remote-protocol.md](docs/spec/remote-protocol.md), ADR-0008).

- Build/run/new-project stay local-only in v0.1 and show a notice in remote
  mode; protocol extensions (watch, push/pull) land as minor versions.
- The server doubles as an embeddable endpoint: `gide server <root>` is also
  runnable standalone for debugging the protocol.
- Connection info is recorded in the configuration: reopening a remote
  project (recent projects) reconnects to its server automatically. If the
  server dies mid-session the UI shows a notice; Ctrl+Shift+R spawns a fresh
  `gide-server` behind the same adapters (P3-3).

## GUI adapter (preview)

A second frontend sits on the same headless core (ADR-0012/0013): `gide-gui`
is a Gio renderer that reads `internal/core/session` through `internal/viewmodel`
— the same session facts the TUI sees, never its own business logic. It is a
nested Go module (`gui/`), so the default `make build` never pulls Gio in and CI
needs no GL headers.

It is a **read-only preview**: file tree, open document, viewport scrolling,
status bar (git branch / ahead / behind / changed, shared LSP phase label) and
tree markers. Editing, save, and an LSP client are not wired yet.

```sh
cd gui && go build -o ../dist/gide-gui .   # Windows: gide-gui.exe
../dist/gide-gui [PROJECT]                 # needs CGO: MinGW-w64 / X11+Wayland+EGL / Metal
```

## Requirements

- **Runtime:** a terminal emulator with 256-color support (tmux/screen friendly).
- **JDK 21+** is required only for the language servers (JDT-LS 1.57.0 ships
  Java 21 bytecode). The IDE itself is a pure Go binary and never needs Java
  unless you open a project it detects as Java/Spring.

## Build

```sh
git clone <repo> Cortado
cd Cortado
make build          # host platform binary in dist/<os>-<arch>/gide
make smoke          # build + automated smoke tests (first frame < 300ms etc.)
make release        # all six targets + SHA256SUMS (needs runtime.zip for packaging)
```

Cross-compilation is CGO-based (tree-sitter parsers are statically linked);
see `RELEASE_CHECKLIST.md` for the per-platform compiler variables.

Run it:

```sh
./dist/linux-amd64/gide .              # open the current directory
./dist/linux-amd64/gide -version
```

## Roadmap

See [`docs/EVOLUTION-PLAN-2026-12.md`](docs/EVOLUTION-PLAN-2026-12.md). In
short: performance budgets and AI-collaboration discipline first (P0), then
on-demand LSP mounting and editor-core decoupling (P1), then search-everywhere
and richer Git UX (P2). Remote development (P3) is in progress: the wire
protocol v0.1 (docs/spec/remote-protocol.md) with its conformance suite has
landed, plus connection info and reconnect (P3-3). MCP tool registry (P4-3:
`.gide/mcp.json`, register-only) and signed self-update (P4-1: `gide update`)
are delivered; the out-of-process extension runtime (P4-2) stays deferred. The
dual-frontend work (headless core + TUI/GUI adapters, ADR-0012/0013) has landed:
the GUI adapter is a read-only preview (`gide-gui`); editing write-back and a
GUI LSP client are subsequent stages.

## Documentation

- [中文 README](README.zh-CN.md)
- [Evolution plan](docs/EVOLUTION-PLAN-2026-12.md)
- [Contributing](docs/CONTRIBUTING.md)
- [Agent rules for AI collaboration](AGENTS.md)
- [Release checklist](RELEASE_CHECKLIST.md) — packaging, embedded JDT-LS provenance

## License

This project is licensed under the MIT License — see [LICENSE](LICENSE).
Third-party runtime resources carry their own licenses:
[`internal/lsp/resources/jdtls/LICENSE`](internal/lsp/resources/jdtls/LICENSE)
(EPL 2.0) and [`internal/lsp/resources/spring-boot/LICENSE`](internal/lsp/resources/spring-boot/LICENSE)
(EPL 1.0).