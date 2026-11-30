package editor

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"unsafe"

	"github.com/rivo/uniseg"
	ts "github.com/tree-sitter/go-tree-sitter"

	forestjava "github.com/alexaandru/go-sitter-forest/java"
	forestproperties "github.com/alexaandru/go-sitter-forest/properties"
	forestxml "github.com/alexaandru/go-sitter-forest/xml"
	forestyaml "github.com/alexaandru/go-sitter-forest/yaml"

	"gide/internal/ui/theme"
)

const maxHighlightSize = 1024 * 1024

type highlightLanguage string

const (
	languageJava       highlightLanguage = "java"
	languageYAML       highlightLanguage = "yaml"
	languageProperties highlightLanguage = "properties"
	languageXML        highlightLanguage = "xml"
)

type highlightCluster struct {
	width int
	token theme.Token
}

type highlightLine struct {
	cells    []int
	clusters []highlightCluster
}

type highlightResult struct {
	lines   []highlightLine
	changed []bool
}

type highlighter struct {
	parser     *ts.Parser
	language   *ts.Language
	kind       highlightLanguage
	tree       *ts.Tree
	treeSource []byte
	previous   []highlightLine
}

func languageForPath(path string) highlightLanguage {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".java":
		return languageJava
	case ".yaml", ".yml":
		return languageYAML
	case ".properties":
		return languageProperties
	case ".xml":
		return languageXML
	default:
		return ""
	}
}

func newHighlighter(kind highlightLanguage) (*highlighter, error) {
	var pointer unsafe.Pointer
	switch kind {
	case languageJava:
		pointer = forestjava.GetLanguage()
	case languageYAML:
		pointer = forestyaml.GetLanguage()
	case languageProperties:
		pointer = forestproperties.GetLanguage()
	case languageXML:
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

func (h *highlighter) close() {
	if h == nil {
		return
	}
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

func (h *highlighter) reset() {
	if h.tree != nil {
		h.tree.Close()
		h.tree = nil
	}
	h.previous = nil
	h.treeSource = nil
}

func (h *highlighter) highlight(ctx context.Context, source []byte) (highlightResult, error) {
	if err := ctx.Err(); err != nil {
		return highlightResult{}, err
	}
	result := highlightResult{}
	if h.tree == nil {
		result.changed = make([]bool, len(bytes.Split(source, []byte{'\n'})))
		for index := range result.changed {
			result.changed[index] = true
		}
	} else {
		edit := sourceEdit(h.treeSource, source)
		oldTree := h.tree.Clone()
		oldTree.Edit(edit)
		newTree := h.parser.Parse(source, oldTree)
		if newTree == nil {
			oldTree.Close()
			return highlightResult{}, errors.New("tree-sitter parsing failed")
		}
		if err := ctx.Err(); err != nil {
			newTree.Close()
			oldTree.Close()
			return highlightResult{}, err
		}
		result.changed = changedRows(oldTree, newTree, edit, len(bytes.Split(source, []byte{'\n'})))
		h.tree.Close()
		h.tree = newTree
		oldTree.Close()
	}
	if h.tree == nil {
		h.tree = h.parser.Parse(source, nil)
		if h.tree == nil {
			return highlightResult{}, errors.New("tree-sitter parsing failed")
		}
	}
	h.treeSource = append(h.treeSource[:0], source...)

	lineStarts := buildLineStarts(source)
	styles := make([]theme.Token, len(source))
	walkSyntax(h.tree.RootNode(), func(node *ts.Node) {
		start, end := int(node.StartByte()), int(node.EndByte())
		if start < 0 || end <= start || end > len(source) {
			return
		}
		if !intersectsChanged(result.changed, lineStarts, start, end) {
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
			if source[index] != '\n' && row < len(result.changed) && result.changed[row] {
				styles[index] = token
			}
		}
	})

	result.lines = make([]highlightLine, len(lineStarts))
	for row, start := range lineStarts {
		end := len(source)
		if row+1 < len(lineStarts) {
			end = lineStarts[row+1] - 1
		}
		if !result.changed[row] && row < len(h.previous) {
			result.lines[row] = h.previous[row]
			continue
		}
		result.lines[row] = buildHighlightLine(string(source[start:end]), styles[start:end])
	}
	h.previous = result.lines
	return result, nil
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

func buildHighlightLine(text string, styles []theme.Token) highlightLine {
	line := highlightLine{}
	graphemes := uniseg.NewGraphemes(text)
	for graphemes.Next() {
		from, _ := graphemes.Positions()
		width := graphemes.Width()
		if graphemes.Str() == "\t" {
			width = 4
		}
		for column := 0; column < width; column++ {
			line.cells = append(line.cells, len(line.clusters))
		}
		token := theme.Token("")
		if from < len(styles) {
			token = styles[from]
		}
		line.clusters = append(line.clusters, highlightCluster{width: width, token: token})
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

func tokenForNode(node *ts.Node, kind highlightLanguage) theme.Token {
	typeName := node.Kind()
	switch kind {
	case languageJava:
		switch typeName {
		case "line_comment", "block_comment":
			return theme.Comment
		case "string_literal", "character_literal", "decimal_integer_literal", "hex_integer_literal", "octal_integer_literal", "decimal_floating_point_literal", "hex_floating_point_literal":
			return theme.String
		case "annotation", "marker_annotation":
			return theme.Annotation
		case "true", "false", "null_literal":
			return theme.Keyword
		}
		if javaKeywords[typeName] {
			return theme.Keyword
		}
	case languageYAML:
		switch typeName {
		case "comment":
			return theme.Comment
		case "double_quote_scalar", "single_quote_scalar", "block_scalar", "string_scalar", "integer_scalar", "float_scalar":
			return theme.String
		case "boolean_scalar", "null_scalar", "tag", "yaml_directive", "tag_directive", "reserved_directive":
			return theme.Keyword
		}
	case languageProperties:
		switch typeName {
		case "comment":
			return theme.Comment
		case "key":
			return theme.Keyword
		case "value", "escape":
			return theme.String
		}
	case languageXML:
		switch typeName {
		case "Comment":
			return theme.Comment
		case "AttValue", "CData", "URI":
			return theme.String
		case "Name":
			parent := node.Parent()
			if parent != nil {
				switch parent.Kind() {
				case "STag", "ETag", "EmptyElemTag", "elementdecl", "AttlistDecl":
					return theme.Keyword
				case "Attribute", "PseudoAtt":
					return theme.Annotation
				}
			}
		case "xml", "version", "encoding", "standalone", "DOCTYPE", "ELEMENT", "ATTLIST", "ENTITY", "NOTATION":
			return theme.Keyword
		}
	}
	return ""
}

type highlightRequest struct {
	context  context.Context
	version  uint64
	language highlightLanguage
	source   []byte
	disabled bool
}

type highlightOutput struct {
	lines   []highlightLine
	changed []bool
	version uint64
	err     error
}

type highlightWorker struct {
	requests     chan highlightRequest
	results      chan highlightOutput
	done         chan struct{}
	deliveryDone chan struct{}
	cancel       context.CancelFunc
	once         sync.Once
}

func startHighlightWorker(apply func(highlightResult, uint64, error)) *highlightWorker {
	worker := &highlightWorker{
		requests:     make(chan highlightRequest, 1),
		results:      make(chan highlightOutput),
		done:         make(chan struct{}),
		deliveryDone: make(chan struct{}),
	}
	ctx, cancel := context.WithCancel(context.Background())
	worker.cancel = cancel
	go func() {
		defer close(worker.deliveryDone)
		for result := range worker.results {
			apply(highlightResult{lines: result.lines, changed: result.changed}, result.version, result.err)
		}
	}()
	go func() {
		defer close(worker.done)
		defer close(worker.results)
		var highlighter *highlighter
		var language highlightLanguage
		defer func() {
			if highlighter != nil {
				highlighter.close()
			}
		}()
		emit := func(result highlightResult, version uint64, err error) bool {
			select {
			case worker.results <- highlightOutput{lines: result.lines, changed: result.changed, version: version, err: err}:
				return true
			case <-ctx.Done():
				return false
			}
		}
		for {
			select {
			case <-ctx.Done():
				return
			case request, ok := <-worker.requests:
				if !ok {
					return
				}
				if request.context.Err() != nil {
					continue
				}
				if request.disabled || request.language == "" {
					if highlighter != nil {
						highlighter.reset()
					}
					if !emit(highlightResult{}, request.version, nil) {
						return
					}
					continue
				}
				if highlighter == nil || language != request.language {
					if highlighter != nil {
						highlighter.close()
					}
					var err error
					highlighter, err = newHighlighter(request.language)
					if err != nil {
						if !emit(highlightResult{}, request.version, err) {
							return
						}
						highlighter = nil
						continue
					}
					language = request.language
				}
				result, err := highlighter.highlight(request.context, request.source)
				if request.context.Err() == nil && !emit(result, request.version, err) {
					return
				}
			}
		}
	}()
	return worker
}

func (w *highlightWorker) stop() {
	if w == nil {
		return
	}
	w.once.Do(func() {
		w.cancel()
		close(w.requests)
		// Delivery may be waiting for the UI goroutine that called Close.
		<-w.done
	})
}
