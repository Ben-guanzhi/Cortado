package ui

import (
	"strconv"
	"strings"
)

type expandedSnippet struct {
	text     string
	tabStops map[int]int
}

func expandSnippet(source string) (expandedSnippet, bool) {
	parser := snippetParser{source: source}
	result, ok := parser.parse()
	if !ok || parser.offset != len(source) {
		return expandedSnippet{}, false
	}
	return result, true
}

func (s expandedSnippet) cursorOffset() int {
	if offset, ok := s.tabStops[1]; ok {
		return offset
	}
	firstIndex := -1
	for index := range s.tabStops {
		if index > 0 && (firstIndex < 0 || index < firstIndex) {
			firstIndex = index
		}
	}
	if firstIndex >= 0 {
		return s.tabStops[firstIndex]
	}
	if offset, ok := s.tabStops[0]; ok {
		return offset
	}
	return len(s.text)
}

type snippetParser struct {
	source string
	offset int
}

func (p *snippetParser) parse() (expandedSnippet, bool) {
	result := expandedSnippet{tabStops: make(map[int]int)}
	var text strings.Builder
	for p.offset < len(p.source) {
		switch p.source[p.offset] {
		case '\\':
			p.offset++
			if p.offset >= len(p.source) {
				return expandedSnippet{}, false
			}
			text.WriteByte(p.source[p.offset])
			p.offset++
		case '$':
			_, placeholder, ok := p.placeholder()
			if !ok {
				return expandedSnippet{}, false
			}
			text.WriteString(placeholder.text)
			for stop, offset := range placeholder.tabStops {
				if _, exists := result.tabStops[stop]; !exists {
					result.tabStops[stop] = text.Len() - len(placeholder.text) + offset
				}
			}
		default:
			text.WriteByte(p.source[p.offset])
			p.offset++
		}
	}
	result.text = text.String()
	return result, true
}

func (p *snippetParser) placeholder() (int, expandedSnippet, bool) {
	p.offset++
	if p.offset >= len(p.source) {
		return 0, expandedSnippet{}, false
	}
	if p.source[p.offset] == '{' {
		p.offset++
		return p.bracedPlaceholder()
	}
	start := p.offset
	for p.offset < len(p.source) && isSnippetDigit(p.source[p.offset]) {
		p.offset++
	}
	if start == p.offset {
		return 0, expandedSnippet{}, false
	}
	index, err := strconv.Atoi(p.source[start:p.offset])
	if err != nil {
		return 0, expandedSnippet{}, false
	}
	return index, expandedSnippet{tabStops: map[int]int{index: 0}}, true
}

func (p *snippetParser) bracedPlaceholder() (int, expandedSnippet, bool) {
	bodyStart := p.offset
	depth := 1
	for p.offset < len(p.source) {
		switch p.source[p.offset] {
		case '\\':
			p.offset += 2
			continue
		case '{':
			if p.offset > bodyStart && p.source[p.offset-1] == '$' {
				depth++
			}
		case '}':
			depth--
			if depth == 0 {
				body := p.source[bodyStart:p.offset]
				p.offset++
				return expandSnippetPlaceholder(body)
			}
		}
		p.offset++
	}
	return 0, expandedSnippet{}, false
}

func expandSnippetPlaceholder(body string) (int, expandedSnippet, bool) {
	separator := strings.IndexAny(body, ":|")
	if separator < 0 {
		index, err := strconv.Atoi(body)
		if err != nil || index < 0 {
			return 0, expandedSnippet{}, false
		}
		return index, expandedSnippet{tabStops: map[int]int{index: 0}}, true
	}
	index, err := strconv.Atoi(body[:separator])
	if err != nil || index < 0 {
		return 0, expandedSnippet{}, false
	}
	value := body[separator+1:]
	if body[separator] == '|' {
		value = firstSnippetChoice(value)
	}
	expanded, ok := expandSnippet(value)
	if !ok {
		return 0, expandedSnippet{}, false
	}
	expanded.tabStops[index] = 0
	return index, expanded, true
}

func firstSnippetChoice(value string) string {
	var choice strings.Builder
	depth := 0
	for offset := 0; offset < len(value); offset++ {
		switch value[offset] {
		case '\\':
			offset++
			if offset < len(value) {
				choice.WriteByte(value[offset])
			}
		case '$':
			if offset+1 < len(value) && value[offset+1] == '{' {
				depth++
			}
			choice.WriteByte(value[offset])
		case '}':
			if depth > 0 {
				depth--
			}
			choice.WriteByte(value[offset])
		case '|':
			if depth == 0 {
				return choice.String()
			}
			choice.WriteByte(value[offset])
		case ',':
			if depth == 0 {
				return choice.String()
			}
			choice.WriteByte(value[offset])
		default:
			choice.WriteByte(value[offset])
		}
	}
	return choice.String()
}

func isSnippetDigit(value byte) bool {
	return value >= '0' && value <= '9'
}
