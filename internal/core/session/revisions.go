package session

import (
	"sync"
)

// Revisions owns the document revision counter and the diagnostic cache that
// belongs to it (ADR-0014 stage 2.3).
//
// One counter drives three staleness decisions, and they must not drift apart:
//
//   - the language-server poll loop drops a batch that raced an edit;
//   - a pending completion or "go to definition" result is discarded if the
//     buffer changed while the request was in flight;
//   - the diagnostic cache refuses to overwrite a batch from an older revision.
//
// The adapter still owns *navigation* revision (it counts user navigation, not
// buffer edits), so that one stays in the view layer. Everything that asks
// "is this result still about the text I have now?" lives here.
//
// All methods are safe for concurrent use: the poll loop, the build workers and
// the UI goroutine touch it from different ones.
type Revisions struct {
	mu    sync.Mutex
	rev   uint64
	cache Cache
}

// Bump invalidates the cached batch and returns the new revision. Opening a
// document and editing it are the same event for staleness purposes: whatever
// the server said before no longer describes this buffer.
func (r *Revisions) Bump() uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.rev++
	r.cache.Reset()
	return r.rev
}

// Invalidate marks the batch for path stale after an edit. The path is passed
// because the cache drops a foreign document outright.
func (r *Revisions) Invalidate(path string) uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.rev++
	r.cache.Invalidate(path, r.rev)
	return r.rev
}

// Revision returns the current counter without changing it. A caller that reads
// it while a request is in flight compares against it later to decide whether
// the result is still fresh.
func (r *Revisions) Revision() uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.rev
}

// Cache exposes the diagnostic batch cache. It is a pointer so the adapter can
// read Server() without going through the counter; the cache has its own mutex.
func (r *Revisions) Cache() *Cache {
	r.mu.Lock()
	defer r.mu.Unlock()
	return &r.cache
}
