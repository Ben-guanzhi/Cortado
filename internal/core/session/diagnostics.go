package session

import (
	"reflect"
	"sync"

	"go.lsp.dev/protocol"
)

// Cache holds the newest diagnostic batch the language server published for
// one document, plus the revision it belongs to. The adapter owns the document
// revision counter (it also drives navigation staleness); the cache only
// remembers which revision its batch describes, so a poll that raced an edit
// cannot overwrite fresher results.
type Cache struct {
	mu          sync.Mutex
	path        string
	revision    uint64
	diagnostics []protocol.Diagnostic
}

// Reset forgets everything; called when the editor switches documents.
func (c *Cache) Reset() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.path = ""
	c.revision = 0
	c.diagnostics = nil
}

// Invalidate marks the cached batch stale after an edit. When the batch belongs
// to a different document it is dropped outright, because it can never apply
// again.
func (c *Cache) Invalidate(path string, revision uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if path != c.path {
		c.path = ""
		c.diagnostics = nil
	}
	c.revision = revision
}

// Accept stores a polled batch and reports whether it changed anything. An
// identical batch for the same revision is ignored, which keeps the poll loop
// from repainting the editor every 200ms.
func (c *Cache) Accept(path string, revision uint64, diagnostics []protocol.Diagnostic) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if path == c.path && revision == c.revision && reflect.DeepEqual(c.diagnostics, diagnostics) {
		return false
	}
	c.path = path
	c.revision = revision
	c.diagnostics = diagnostics
	return true
}

// Server returns the document the cached batch belongs to and the batch itself.
func (c *Cache) Server() (string, []protocol.Diagnostic) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.path, c.diagnostics
}
