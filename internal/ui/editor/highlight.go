package editor

import (
	"gide/internal/editor-core"
)

// The highlight engine lives in internal/editor-core (pure logic, no view
// imports). This shim keeps the component layer terse: unexported aliases for
// the engine vocabulary plus constructor wrappers.

type (
	highlightLine     = core.HighlightLine
	highlightCluster  = core.HighlightCluster
	highlightResult   = core.HighlightResult
	highlightRequest  = core.HighlightRequest
	highlightLanguage = core.Language
)

const (
	languageJava       = core.LanguageJava
	languageYAML       = core.LanguageYAML
	languageProperties = core.LanguageProperties
	languageXML        = core.LanguageXML
)

type highlightWorker = core.HighlightWorker

const maxHighlightSize = core.MaxHighlightSize

func languageForPath(path string) highlightLanguage {
	return core.LanguageForPath(path)
}

func newHighlighter(kind highlightLanguage) (core.Highlighter, error) {
	return core.NewHighlighter(kind)
}

func startHighlightWorker(apply func(highlightResult, uint64, error)) *highlightWorker {
	return core.StartHighlightWorker(apply)
}
