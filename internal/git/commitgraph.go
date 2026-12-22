package git

import (
	"fmt"
	"strings"

	"github.com/go-git/go-git/v5/plumbing"
)

// RenderCommitGraph renders the commit list newest-first as an ASCII graph
// (git log --graph style): first-parent chains are vertical '*' columns,
// merges open side columns, and closing side lanes draw '/' connectors.
func RenderCommitGraph(commits []CommitInfo) string {
	if len(commits) == 0 {
		return ""
	}
	// columns maps an open line (a commit whose descendants flow through)
	// to its column index.
	columns := make(map[plumbing.Hash]int)
	nextColumn := 0
	type graphRow struct {
		glyphs  []rune
		col     int
		extra   []int // side columns opened by a merge on this row
		message string
		owners  map[int]plumbing.Hash
	}
	rows := make([]graphRow, 0, len(commits))
	extraLanes := map[int]bool{}
	for _, commit := range commits {
		col, open := columns[commit.Hash]
		if !open {
			col = nextColumn
			nextColumn++
			columns[commit.Hash] = col
		}
		var extra []int
		if len(commit.Parents) > 0 {
			// The first parent continues the same column.
			columns[commit.Parents[0]] = col
			delete(columns, commit.Hash)
			for _, parent := range commit.Parents[1:] {
				pcol, exists := columns[parent]
				if !exists {
					pcol = nextColumn
					nextColumn++
					extraLanes[pcol] = true
				}
				columns[parent] = pcol
				extra = append(extra, pcol)
			}
		}
		width := nextColumn
		glyphs := make([]rune, width)
		for i := range glyphs {
			glyphs[i] = ' '
		}
		for _, c := range columns {
			if glyphs[c] == ' ' {
				glyphs[c] = '|'
			}
		}
		glyphs[col] = '*'
		for _, c := range extra {
			glyphs[c] = '*'
		}
		owners := make(map[int]plumbing.Hash, len(columns))
		for hash, c := range columns {
			owners[c] = hash
		}
		message := strings.TrimSpace(commit.Message)
		if message == "" {
			message = "(no message)"
		}
		rows = append(rows, graphRow{
			glyphs:  glyphs,
			col:     col,
			extra:   extra,
			message: fmt.Sprintf("%s %s", commit.Hash.String()[:7], message),
			owners:  owners,
		})
	}
	// Insert connector rows: merges open side lanes; a side lane closes
	// with '/' when the commit owning it is drawn on another column.
	rendered := make([]string, 0, len(rows)+len(rows)/4)
	closed := map[int]bool{}
	for index, entry := range rows {
		if index+1 < len(rows) {
			next := rows[index+1]
			for lane := range entry.owners {
				if lane == next.col || closed[lane] || !extraLanes[lane] {
					continue
				}
				if _, stillOpen := next.owners[lane]; !stillOpen {
					// The owner commit is drawn at another column:
					// close this side lane above it.
					connector := make([]rune, len(entry.glyphs))
					for l := range entry.owners {
						if l == lane {
							connector[l] = '/'
						} else if connector[l] == ' ' {
							connector[l] = '|'
						}
					}
					rendered = append(rendered, string(connector))
					closed[lane] = true
				}
			}
		}
		rendered = append(rendered, string(entry.glyphs)+" "+entry.message)
		if len(entry.extra) == 0 {
			continue
		}
		connector := make([]rune, len(entry.glyphs))
		for i := range connector {
			connector[i] = ' '
		}
		for _, c := range entry.extra {
			connector[c] = '|'
			if c > entry.col {
				connector[entry.col] = '\\'
				for i := entry.col + 1; i < c; i++ {
					connector[i] = '|'
				}
			} else if c < entry.col {
				connector[entry.col] = '/'
				for i := c + 1; i < entry.col; i++ {
					connector[i] = '|'
				}
			}
		}
		rendered = append(rendered, string(connector))
	}
	return strings.Join(rendered, "\n")
}
