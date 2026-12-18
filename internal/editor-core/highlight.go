// Package core holds the editor's pure logic: syntax highlighting driven by
// tree-sitter. It deliberately has no view dependencies (no tview/tcell); the
// only workspace import is the theme Token vocabulary, which is a plain
// string enum shared by every renderer. A future second binding (e.g. a
// non-TUI renderer) can consume this package unchanged.
package core

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"sort"
	"strings"
	"unsafe"

	"github.com/rivo/uniseg"
	ts "github.com/tree-sitter/go-tree-sitter"

	forestjava "github.com/alexaandru/go-sitter-forest/java"
	forestproperties "github.com/alexaandru/go-sitter-forest/properties"
	forestxml "github.com/alexaandru/go-sitter-forest/xml"
	forestyaml "github.com/alexaandru/go-sitter-forest/yaml"

	"gide/internal/syntax"
)

// MaxHighlightSize is the source size above which highlighting is skipped.
const MaxHighlightSize = 1024 * 1024

// Language identifies a tree-sitter grammar supported by the engine.
type Language string

const (
	LanguageJava       Language = "java"
	LanguageYAML       Language = "yaml"
	LanguageProperties Language = "properties"
	LanguageXML        Language = "xml"
)

// LanguageForPath maps a file extension to a highlight language; unknown
// extensions return an empty language (no highlighting).
func LanguageForPath(path string) Language {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".java":
		return LanguageJava
	case ".yaml", ".yml":
		return LanguageYAML
	case ".properties":
		return LanguageProperties
	case ".xml":
		return LanguageXML
	default:
		return ""
	}
}

// HighlightCluster is one grapheme cluster of a highlighted line with its
// rendering token.
type HighlightCluster struct {
	Width int
	Token syntax.Token
}

// HighlightLine is the per-line rendering model: cell token indexes plus the
// cluster run for the line.
type HighlightLine struct {
	Cells    []int
	Clusters []HighlightCluster
}

// HighlightResult is one highlighting pass: the computed lines plus the rows
// that changed since the previous pass.
type HighlightResult struct {
	Lines   []HighlightLine
	Changed []bool
}

// Highlighter incrementally tokenizes one document with a tree-sitter
// grammar. Implementations must be safe for concurrent use of Highlight with
// a single CancelFunc-driven lifecycle; Close releases parser resources.
type Highlighter interface {
	Highlight(ctx context.Context, source []byte) (HighlightResult, error)
	Reset()
	Close()
}

type highlighter struct {
	parser     *ts.Parser
	language   *ts.Language
	kind       Language
	tree       *ts.Tree
	treeSource []byte
	previous   []HighlightLine
}

// NewHighlighter builds a highlighter for one grammar.
func NewHighlighter(kind Language) (Highlighter, error) {
	var pointer unsafe.Pointer
	switch kind {
	case LanguageJava:
		pointer = forestjava.GetLanguage()
	case LanguageYAML:
		pointer = forestyaml.GetLanguage()
	case LanguageProperties:
		pointer = forestproperties.GetLanguage()
	case LanguageXML:
		pointer = forestxml.GetLanguage()
	default:
		return nil, errors.New("unsupported highlight language")
	}
	language := ts.NewLanguage(pointer)
	parser := ts.NewParser()
	if err := parser.SetLanguage(language); err != nil {
		parser.Close()
		return nil, err
	}
	return &highlighter{parser: parser, language: language, kind: kind}, nil
}

func (h *highlighter) Highlight(ctx context.Context, source []byte) (HighlightResult, error) {
	if err := ctx.Err(); err != nil {
		return HighlightResult{}, err
	}
	result := HighlightResult{}
	if h.tree == nil {
		result.Changed = make([]bool, len(bytes.Split(source, []byte{'\n'})))
		for index := range result.Changed {
			result.Changed[index] = true
		}
	} else {
		edit := sourceEdit(h.treeSource, source)
		oldTree := h.tree.Clone()
		oldTree.Edit(edit)
		newTree := h.parser.Parse(source, oldTree)
		if newTree == nil {
			oldTree.Close()
			return HighlightResult{}, errors.New("tree-sitter parsing failed")
		}
		if err := ctx.Err(); err != nil {
			newTree.Close()
			oldTree.Close()
			return HighlightResult{}, err
		}
		result.Changed = changedRows(oldTree, newTree, edit, len(bytes.Split(source, []byte{'\n'})))
		h.tree.Close()
		h.tree = newTree
		oldTree.Close()
	}
	if h.tree == nil {
		h.tree = h.parser.Parse(source, nil)
		if h.tree == nil {
			return HighlightResult{}, errors.New("tree-sitter parsing failed")
		}
	}
	h.treeSource = append(h.treeSource[:0], source...)

	lineStarts := buildLineStarts(source)
	styles := make([]syntax.Token, len(source))
	walkSyntax(h.tree.RootNode(), func(node *ts.Node) {
		start, end := int(node.StartByte()), int(node.EndByte())
		if start < 0 || end <= start || end > len(source) {
			return
		}
		if !intersectsChanged(result.Changed, lineStarts, start, end) {
			return
		}
		token := tokenForNode(node, h.kind)
		if token == "" {
			return
		}
		row := sortSearch(lineStarts, start)
		for index := start; index < end; index++ {
			if index > start && source[index-1] == '\n' {
				row++
			}
			if source[index] != '\n' && row < len(result.Changed) && result.Changed[row] {
				styles[index] = token
			}
		}
	})

	result.Lines = make([]HighlightLine, len(lineStarts))
	for row, start := range lineStarts {
		end := len(source)
		if row+1 < len(lineStarts) {
			end = lineStarts[row+1] - 1
		}
		if !result.Changed[row] && row < len(h.previous) {
			result.Lines[row] = h.previous[row]
			continue
		}
		result.Lines[row] = buildHighlightLine(string(source[start:end]), styles[start:end])
	}
	h.previous = result.Lines
	return result, nil
}

func (h *highlighter) Reset() {
	if h.tree != nil {
		h.tree.Close()
		h.tree = nil
	}
	h.previous = nil
	h.treeSource = nil
}

func (h *highlighter) Close() {
	if h.tree != nil {
		h.tree.Close()
		h.tree = nil
	}
	if h.parser != nil {
		h.parser.Close()
		h.parser = nil
	}
	h.previous = nil
	h.treeSource = nil
}

func buildLineStarts(source []byte) []int {
	starts := []int{0}
	for index, value := range source {
		if value == '\n' {
			starts = append(starts, index+1)
		}
	}
	return starts
}

func buildHighlightLine(text string, styles []syntax.Token) HighlightLine {
	line := HighlightLine{}
	graphemes := uniseg.NewGraphemes(text)
	for graphemes.Next() {
		from, _ := graphemes.Positions()
		width := graphemes.Width()
		if graphemes.Str() == "\t" {
			width = 4
		}
		for column := 0; column < width; column++ {
			line.Cells = append(line.Cells, len(line.Clusters))
		}
		token := syntax.Token("")
		if from < len(styles) {
			token = styles[from]
		}
		line.Clusters = append(line.Clusters, HighlightCluster{Width: width, Token: token})
	}
	return line
}

func intersectsChanged(changed []bool, starts []int, start, end int) bool {
	if len(changed) == 0 || start >= end {
		return false
	}
	row := sortSearch(starts, start)
	if row >= len(changed) {
		row = len(changed) - 1
	}
	last := sortSearch(starts, end-1)
	if last >= len(changed) {
		last = len(changed) - 1
	}
	for index := row; index <= last; index++ {
		if changed[index] {
			return true
		}
	}
	return false
}

func sortSearch(values []int, target int) int {
	index := sort.Search(len(values), func(index int) bool { return values[index] > target }) - 1
	if index < 0 {
		return 0
	}
	return index
}

func changedRows(oldTree, newTree *ts.Tree, edit *ts.InputEdit, lineCount int) []bool {
	changed := make([]bool, lineCount)
	first := int(edit.StartPosition.Row)
	last := int(edit.NewEndPosition.Row)
	if edit.OldEndPosition.Row != edit.NewEndPosition.Row {
		last = lineCount - 1
	}
	ranges := oldTree.ChangedRanges(newTree)
	if len(ranges) == 0 {
		ranges = []ts.Range{{StartPoint: edit.StartPosition, EndPoint: edit.NewEndPosition}}
	}
	for _, changedRange := range ranges {
		rangeFirst := int(changedRange.StartPoint.Row) - 1
		rangeLast := int(changedRange.EndPoint.Row) + 1
		if edit.OldEndPosition.Row != edit.NewEndPosition.Row && rangeFirst > first {
			rangeFirst = first
		}
		if rangeFirst < first {
			first = rangeFirst
		}
		if rangeLast > last {
			last = rangeLast
		}
	}
	if first < 0 {
		first = 0
	}
	if last >= lineCount {
		last = lineCount - 1
	}
	for row := first; row <= last; row++ {
		changed[row] = true
	}
	return changed
}

func sourceEdit(previous, current []byte) *ts.InputEdit {
	prefix := 0
	for prefix < len(previous) && prefix < len(current) && previous[prefix] == current[prefix] {
		prefix++
	}
	for prefix > 0 && prefix < len(previous) && previous[prefix]&0xc0 == 0x80 {
		prefix--
	}
	suffix := 0
	for suffix < len(previous)-prefix && suffix < len(current)-prefix && previous[len(previous)-1-suffix] == current[len(current)-1-suffix] {
		suffix++
	}
	for suffix > 0 && suffix < len(current) && current[len(current)-suffix]&0xc0 == 0x80 {
		suffix--
	}
	return &ts.InputEdit{
		StartByte:      uint(prefix),
		OldEndByte:     uint(len(previous) - suffix),
		NewEndByte:     uint(len(current) - suffix),
		StartPosition:  pointAt(previous, prefix),
		OldEndPosition: pointAt(previous, len(previous)-suffix),
		NewEndPosition: pointAt(current, len(current)-suffix),
	}
}

func pointAt(source []byte, offset int) ts.Point {
	point := ts.Point{}
	for index := 0; index < offset; index++ {
		if source[index] == '\n' {
			point.Row++
			point.Column = 0
		} else {
			point.Column++
		}
	}
	return point
}

func walkSyntax(node *ts.Node, visit func(*ts.Node)) {
	visit(node)
	for index := uint(0); index < node.ChildCount(); index++ {
		walkSyntax(node.Child(index), visit)
	}
}

var javaKeywords = map[string]bool{
	"abstract": true, "assert": true, "break": true, "case": true, "catch": true,
	"class": true, "continue": true, "default": true, "do": true, "else": true,
	"enum": true, "exports": true, "extends": true, "final": true, "finally": true,
	"for": true, "if": true, "implements": true, "import": true, "instanceof": true,
	"interface": true, "module": true, "native": true, "new": true, "non-sealed": true,
	"open": true, "opens": true, "package": true, "permits": true, "private": true,
	"protected": true, "provides": true, "public": true, "requires": true, "record": true,
	"return": true, "sealed": true, "static": true, "strictfp": true, "switch": true,
	"synchronized": true, "throw": true, "throws": true, "to": true, "transient": true,
	"transitive": true, "try": true, "uses": true, "volatile": true, "when": true,
	"while": true, "with": true, "yield": true,
}

func tokenForNode(node *ts.Node, kind Language) syntax.Token {
	typeName := node.Kind()
	switch kind {
	case LanguageJava:
		switch typeName {
		case "line_comment", "block_comment":
			return syntax.Comment
		case "string_literal", "character_literal", "decimal_integer_literal", "hex_integer_literal", "octal_integer_literal", "decimal_floating_point_literal", "hex_floating_point_literal":
			return syntax.String
		case "annotation", "marker_annotation":
			return syntax.Annotation
		case "true", "false", "null_literal":
			return syntax.Keyword
		}
		if javaKeywords[typeName] {
			return syntax.Keyword
		}
	case LanguageYAML:
		switch typeName {
		case "comment":
			return syntax.Comment
		case "double_quote_scalar", "single_quote_scalar", "block_scalar", "string_scalar", "integer_scalar", "float_scalar":
			return syntax.String
		case "boolean_scalar", "null_scalar", "tag", "yaml_directive", "tag_directive", "reserved_directive":
			return syntax.Keyword
		}
	case LanguageProperties:
		switch typeName {
		case "comment":
			return syntax.Comment
		case "key":
			return syntax.Keyword
		case "value", "escape":
			return syntax.String
		}
	case LanguageXML:
		switch typeName {
		case "Comment":
			return syntax.Comment
		case "AttValue", "CData", "URI":
			return syntax.String
		case "Name":
			parent := node.Parent()
			if parent != nil {
				switch parent.Kind() {
				case "STag", "ETag", "EmptyElemTag", "elementdecl", "AttlistDecl":
					return syntax.Keyword
				case "Attribute", "PseudoAtt":
					return syntax.Annotation
				}
			}
		case "xml", "version", "encoding", "standalone", "DOCTYPE", "ELEMENT", "ATTLIST", "ENTITY", "NOTATION":
			return syntax.Keyword
		}
	}
	return ""
}
