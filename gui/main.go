// Command gide-gui is the GUI adapter: a thin renderer over internal/viewmodel.
//
// It owns NO business logic. Everything drawn here comes from viewmodel.Document
// and viewmodel.Status; colours come from internal/syntax. Since G4 the state it
// draws is a real session (internal/core/session), not a demo: the file tree,
// the open document and the viewport are the same facts the TUI sees.
//
// The GUI lives in its own module so the TUI build never pulls Gio in and CI does
// not need GL headers:
//
//	cd gui && go build -o ../dist/gide-gui . && ../dist/gide-gui [PROJECT]
package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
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
)

var t0 = time.Now()

const visibleRows = 40

func main() {
	source, err := newSessionSource(context.Background(), projectRoot(os.Args[1:]))
	if err != nil {
		// A failed walk is not fatal: the window opens on an empty tree and the
		// status bar carries the reason (Host.Start has the same tolerance).
		fmt.Fprintln(os.Stderr, "gui:", err)
	}
	go func() {
		window := new(app.Window)
		window.Option(app.Title("gide-gui"), app.Size(unit.Dp(1100), unit.Dp(760)))

		materialTheme := material.NewTheme()
		// gofont carries no CJK glyphs, so pull one system font in. Without this
		// every Chinese comment renders as tofu boxes.
		materialTheme.Shaper = text.NewShaper(text.WithCollection(loadFonts()))

		frame := source.Frame()
		u := newUI(frame)
		u.sink = sourceSink{source: source}
		var ops op.Ops
		firstFrame := true
		for {
			switch event := window.Event().(type) {
			case app.DestroyEvent:
				closeSession(source)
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
				// carries. The loop is unchanged since G0; only the source behind
				// it became real.
				u.applyFrame(source, visibleRows)
				u.draw(gtx, materialTheme)
				event.Frame(gtx.Ops)
				// Ctrl+Q is handled inside draw (it owns the key filters); the
				// close sequence runs here, before the process exits.
				if u.quit {
					closeSession(source)
					os.Exit(0)
				}
			}
		}
	}()
	app.Main()
}

// projectRoot resolves the session root: the first argument, or the working
// directory. It is made absolute so paths shown in the header and the tree are
// stable against a later chdir, which the adapter never does but a test might.
func projectRoot(args []string) string {
	root := "."
	if len(args) > 0 && args[0] != "" {
		root = args[0]
	}
	absolute, err := filepath.Abs(root)
	if err != nil {
		return root
	}
	return absolute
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
