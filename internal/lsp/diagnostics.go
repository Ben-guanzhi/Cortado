package lsp

import (
	"sync"

	"go.lsp.dev/protocol"
)

type DiagnosticCache struct {
	mu          sync.RWMutex
	diagnostics map[protocol.DocumentURI][]protocol.Diagnostic
}

func NewDiagnosticCache() *DiagnosticCache {
	return &DiagnosticCache{diagnostics: make(map[protocol.DocumentURI][]protocol.Diagnostic)}
}

func (c *DiagnosticCache) Set(uri protocol.DocumentURI, diagnostics []protocol.Diagnostic) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.diagnostics[uri] = cloneDiagnostics(diagnostics)
}

func (c *DiagnosticCache) Get(uri protocol.DocumentURI) []protocol.Diagnostic {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return cloneDiagnostics(c.diagnostics[uri])
}

func (c *DiagnosticCache) Delete(uri protocol.DocumentURI) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.diagnostics, uri)
}

func (c *DiagnosticCache) Snapshot() map[protocol.DocumentURI][]protocol.Diagnostic {
	c.mu.RLock()
	defer c.mu.RUnlock()
	result := make(map[protocol.DocumentURI][]protocol.Diagnostic, len(c.diagnostics))
	for uri, diagnostics := range c.diagnostics {
		result[uri] = cloneDiagnostics(diagnostics)
	}
	return result
}

func cloneDiagnostics(diagnostics []protocol.Diagnostic) []protocol.Diagnostic {
	if diagnostics == nil {
		return nil
	}
	result := make([]protocol.Diagnostic, len(diagnostics))
	for index, diagnostic := range diagnostics {
		diagnostic.Tags = append([]protocol.DiagnosticTag(nil), diagnostic.Tags...)
		diagnostic.RelatedInformation = append([]protocol.DiagnosticRelatedInformation(nil), diagnostic.RelatedInformation...)
		if diagnostic.CodeDescription != nil {
			description := *diagnostic.CodeDescription
			diagnostic.CodeDescription = &description
		}
		diagnostic.Code = cloneDiagnosticValue(diagnostic.Code)
		diagnostic.Data = cloneDiagnosticValue(diagnostic.Data)
		result[index] = diagnostic
	}
	return result
}

func cloneDiagnosticValue(value interface{}) interface{} {
	switch value := value.(type) {
	case map[string]interface{}:
		result := make(map[string]interface{}, len(value))
		for key, item := range value {
			result[key] = cloneDiagnosticValue(item)
		}
		return result
	case []interface{}:
		result := make([]interface{}, len(value))
		for index, item := range value {
			result[index] = cloneDiagnosticValue(item)
		}
		return result
	default:
		return value
	}
}
