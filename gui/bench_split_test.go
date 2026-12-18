package main

import (
	"context"
	"fmt"
	"strings"
	"testing"

	editorcore "gide/internal/editor-core"
)

// BenchmarkEngineScales isolates the tree-sitter engine's cost per window size,
// which is what decides whether colouring 40 rows per frame is affordable.
func BenchmarkEngineScales(b *testing.B) {
	for _, rows := range []int{4, 10, 40} {
		lines := make([]string, rows)
		for i := range lines {
			lines[i] = fmt.Sprintf("    String value%d = compute(%d); // 注释", i, i)
		}
		source := []byte(strings.Join(lines, "\n"))
		b.Run(fmt.Sprintf("%d-rows", rows), func(b *testing.B) {
			// Same-instance: the engine keeps its parse tree, so later calls are
			// incremental (this is the shape the adapter uses while one file is open).
			engine, err := editorcore.NewHighlighter(editorcore.LanguageJava)
			if err != nil {
				b.Fatal(err)
			}
			defer engine.Close()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if _, err := engine.Highlight(context.Background(), source); err != nil {
					b.Fatal(err)
				}
			}
		})
		b.Run(fmt.Sprintf("%d-rows-fresh", rows), func(b *testing.B) {
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				engine, err := editorcore.NewHighlighter(editorcore.LanguageJava)
				if err != nil {
					b.Fatal(err)
				}
				if _, err := engine.Highlight(context.Background(), source); err != nil {
					b.Fatal(err)
				}
				engine.Close()
			}
		})
	}
}
