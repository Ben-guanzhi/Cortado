package main

import (
	"sync"
	"testing"
)

// TestCloseSessionIsSafeFromBothExitPaths is the ADR-0015 §6 close-order race:
// the DestroyEvent handler and the Ctrl+Q path both call closeSession, and they
// can do it at the same moment. Host.Close must run the shutdown work once and
// must not close the same done channel twice.
func TestCloseSessionIsSafeFromBothExitPaths(t *testing.T) {
	source := newTestSession(t)

	var callers sync.WaitGroup
	for i := 0; i < 8; i++ {
		callers.Add(1)
		go func() {
			defer callers.Done()
			closeSession(source)
		}()
	}
	callers.Wait()

	if got := source.host.State(); got.String() != "closed" {
		t.Fatalf("host state = %s, want closed", got)
	}
	// A second close after the race must stay a no-op, not a second shutdown.
	closeSession(source)
}

// TestCloseSessionSkipsSourcesWithoutClose is the demo/test path: a Source with
// no shutdown work must not make the exit path panic or block.
func TestCloseSessionSkipsSourcesWithoutClose(t *testing.T) {
	// demoSource implements Source but has no Close: the helper must return
	// immediately instead of panicking on the failed type assertion.
	closeSession(&demoSource{})
}
