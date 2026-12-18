// Command gide-gui is the GUI adapter: a thin renderer over internal/viewmodel.
//
// It owns NO business logic. Everything drawn here comes from viewmodel.Document
// and viewmodel.Status; colours come from internal/syntax. When the core is
// extracted (ADR-0012 step P1), this file only swaps its demo source for the real
// session, and nothing else changes.
//
// The GUI lives in its own module so the TUI build never pulls Gio in and CI does
// not need GL headers:
//
//	cd gui && go build -o ../dist/gide-gui . && ../dist/gide-gui
package main

import (
	"fmt"
	"os"
	"time"

	"gioui.org/app"
	"gioui.org/font"
	"gioui.org/font/gofont"
	"gioui.org/font/opentype"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget/material"

	"gide/internal/viewmodel"
)

var t0 = time.Now()

const visibleRows = 40

func main() {
	var source Source = newDemoSource()
	go func() {
		window := new(app.Window)
		window.Option(app.Title("gide-gui"), app.Size(unit.Dp(1100), unit.Dp(760)))

		materialTheme := material.NewTheme()
		// gofont carries no CJK glyphs, so pull one system font in. Without this
		// every Chinese comment renders as tofu boxes.
		materialTheme.Shaper = text.NewShaper(text.WithCollection(loadFonts()))

		frame := source.Frame()
		u := newUI(frame)
		var ops op.Ops
		firstFrame := true
		for {
			switch event := window.Event().(type) {
			case app.DestroyEvent:
				if event.Err != nil {
					fmt.Fprintln(os.Stderr, "gui:", event.Err)
					os.Exit(1)
				}
				// app.Main() blocks forever on desktop platforms. Once this
				// goroutine returns there is nothing left to schedule, so the Go
				// runtime reports a deadlock instead of terminating. Exit explicitly
				// on the last (currently only) window's DestroyEvent.
				os.Exit(0)
			case app.FrameEvent:
				if firstFrame {
					firstFrame = false
					fmt.Printf("FIRST_FRAME ms=%d\n", time.Since(t0).Milliseconds())
				}
				gtx := layout.Context{
					Ops:         &ops,
					Metric:      event.Metric,
					Constraints: layout.Exact(event.Size),
					Source:      event.Source,
					Now:         event.Now,
				}
				// One snapshot per frame, then the window for the viewport it
				// carries. G4 swaps the source for core/session; the loop itself does
				// not change.
				u.applyFrame(source, visibleRows)
				u.draw(gtx, materialTheme)
				event.Frame(gtx.Ops)
				// Ctrl+Q is handled inside draw (it owns the key filters).
				u.quitNow()
			}
		}
	}()
	app.Main()
}

// demoSource stands in for the core session until it exists. It keeps all
// 200k lines so the adapter is exercised against a real total, but only ever
// hands the renderer the window it asked for: draw what the model gives you,
// never the whole file.
type demoSource struct {
	path     string
	language string
	total    int

	// viewport is the shared scroll position (viewmodel.Frame includes it by
	// decision): the adapter writes, the source clamps and echoes back.
	viewport viewmodel.Viewport
}

func newDemoSource() *demoSource {
	return &demoSource{
		path:     "src/main/java/demo/DemoApplication.java",
		language: "java",
		total:    200000,
	}
}

// Document implements Source: it hands out one screen of a 200k-line stand-in
// buffer and never the whole thing.
func (s *demoSource) Document(first, rows int) viewmodel.Document {
	if rows < 1 {
		rows = 1
	}
	if first < 0 {
		first = 0
	}
	lines := make([]string, 0, rows)
	for i := 0; i < rows; i++ {
		lines = append(lines, s.line(first+i+1))
	}
	return viewmodel.Document{
		Path:      s.path,
		Language:  s.language,
		Dirty:     false,
		FirstLine: first + 1,
		Lines:     lines,
		Total:     s.total,
	}
}

// line renders buffer line number n (1-based). The pattern is deterministic so a
// reviewer can tell from the screen which buffer line is on top.
func (s *demoSource) line(n int) string {
	index := n - 1
	switch {
	case index%7 == 0:
		return fmt.Sprintf("%6d  // 中文注释：第 %d 行，面向 Spring Boot 的终端 IDE", n, n)
	case index%5 == 0:
		return fmt.Sprintf("%6d      return service.load(\"订单\");", n)
	default:
		return fmt.Sprintf("%6d      var value = compute(%d);", n, index)
	}
}

// tree is the file-tree demo: the shape the project walk produces (pre-order,
// Depth, Expanded), with one collapsed folder and one changed file so the fold
// markers and the git marker are both visible on first run.
func (s *demoSource) Tree() viewmodel.Tree {
	return viewmodel.Tree{
		Root: "cortado",
		Open: true,
		Nodes: []viewmodel.FileNode{
			{Name: "src", Path: "src", Dir: true, Expanded: true},
			{Name: "main", Path: "src/main", Dir: true, Expanded: true, Depth: 1},
			{Name: "java", Path: "src/main/java", Dir: true, Expanded: true, Depth: 2},
			{Name: "demo", Path: "src/main/java/demo", Dir: true, Expanded: true, Depth: 3},
			{Name: "DemoApplication.java", Path: s.path, Depth: 4, Changed: true},
			{Name: "resources", Path: "src/main/resources", Dir: true, Depth: 2},
			{Name: "application.properties", Path: "src/main/resources/application.properties", Depth: 3},
			{Name: "test", Path: "src/test", Dir: true, Depth: 1},
			{Name: "DemoApplicationTests.java", Path: "src/test/DemoApplicationTests.java", Depth: 2},
			{Name: "pom.xml", Path: "pom.xml"},
			{Name: "README.md", Path: "README.md"},
		},
		Cursor: 4,
	}
}

func (s *demoSource) Theme() viewmodel.Theme {
	// The theme list and the current name belong to the contract, not to this
	// adapter: F10 cycles exactly the names the TUI would accept, and a real
	// session will supply the same struct from config.
	return viewmodel.Theme{Name: "dark"}
}

func (s *demoSource) Status() viewmodel.Status {
	return viewmodel.Status{
		Project: "cortado",
		Branch:  "feat/p1-on-demand-lsp-and-editor-core",
		Dirty:   true,
		Path:    s.path,
		Line:    1,
		Column:  9,
		Message: "gui adapter — viewmodel only",
	}
}

// loadFonts returns gofont plus one system font that covers CJK. Gio does not
// enumerate system fonts, so the candidates are explicit; missing entries are
// skipped and the app still runs (with tofu) rather than refusing to start.
func loadFonts() []font.FontFace {
	faces := append([]font.FontFace{}, gofont.Collection()...)
	for _, path := range cjkFontCandidates() {
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		// ParseCollection handles both single fonts and .ttc collections, and is
		// the same call gofont uses, so the face types always match.
		collection, err := opentype.ParseCollection(data)
		if err != nil || len(collection) == 0 {
			continue
		}
		return append(faces, collection...)
	}
	fmt.Fprintln(os.Stderr, "gui: no CJK font found; Chinese text will render as boxes")
	return faces
}

func cjkFontCandidates() []string {
	return []string{
		`C:\Windows\Fonts\simhei.ttf`,
		`C:\Windows\Fonts\msyh.ttc`,
		`C:\Windows\Fonts\simsun.ttc`,
		"/System/Library/Fonts/PingFang.ttc",
		"/System/Library/Fonts/Hiragino Sans GB.ttc",
		"/usr/share/fonts/opentype/noto/NotoSansCJK-Regular.ttc",
		"/usr/share/fonts/truetype/dejavu/DejaVuSans.ttf",
	}
}

// Total implements Source.
func (s *demoSource) Total() int { return s.total }

// Layout implements Source. The demo has no config to read, so it reports the
// adapter's default preference.
func (s *demoSource) Layout() viewmodel.Layout { return viewmodel.Layout{TreeOpen: true} }

// Viewport implements Source. The demo has no session, so it hands back the
// position the adapter last pushed — which already exercises the round trip the
// real core will do (clamp, echo, adapter compares).
func (s *demoSource) Viewport() viewmodel.Viewport { return s.viewport }

// SetViewport implements Source.
func (s *demoSource) SetViewport(v viewmodel.Viewport) { s.viewport = v.Clamp(s.total) }

// Frame implements Source: the whole snapshot in one value. The viewport inside
// it is whatever the source last accepted, which is what an adapter reads to
// start from (the core owns that number, the adapter only writes it).
func (s *demoSource) Frame() viewmodel.Frame {
	return viewmodel.Frame{
		Project:  viewmodel.Project{Name: "cortado", Root: "/demo"},
		Document: s.Document(s.viewport.FirstLine, visibleRows),
		Status:   s.Status(),
		Tree:     s.Tree(),
		Theme:    s.Theme(),
		Layout:   s.Layout(),
		Git:      s.GitStatus(),
		Viewport: s.viewport,
	}
}

// Window implements Source: exactly the requested screen, never the buffer.
func (s *demoSource) Window(first, rows int) viewmodel.Document {
	return s.Document(first, rows)
}

// GitStatus implements the git part of Frame. The demo has no repository, so it
// reports the tree the file list already shows: one changed file, no branch
// divergence. A real session fills this from internal/git.
func (s *demoSource) GitStatus() viewmodel.GitStatus {
	return viewmodel.GitStatus{
		Branch:   "feat/p1-on-demand-lsp-and-editor-core",
		Modified: 1,
		Changed:  []viewmodel.ChangedFile{{Path: s.path, Kind: "modified"}},
	}
}
