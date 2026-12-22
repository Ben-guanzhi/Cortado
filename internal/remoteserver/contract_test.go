package remoteserver

import (
	"testing"

	"gide/internal/remoteproto"
)

// TestHandlersMatchProtocolMethods is the anti-drift fixture for the remote
// whitelist (ADR-0012 §4): every method the protocol declares must have a
// handler, and no handler may exist for a method the protocol does not declare.
// Before this test the 17 git/lsp method names were raw string literals that
// could silently diverge from the client side.
func TestHandlersMatchProtocolMethods(t *testing.T) {
	handlers := (&Server{}).handlers()
	declared := make(map[string]bool, len(remoteproto.HandlerMethods()))
	for _, method := range remoteproto.HandlerMethods() {
		declared[method] = true
		if _, ok := handlers[method]; !ok {
			t.Fatalf("protocol method %q has no handler", method)
		}
	}
	if len(declared) != len(remoteproto.HandlerMethods()) {
		t.Fatal("HandlerMethods returned duplicates")
	}
	for method := range handlers {
		if !declared[method] {
			t.Fatalf("handler %q is not a declared protocol method", method)
		}
	}
	if len(handlers) != len(declared) {
		t.Fatalf("whitelist has %d entries, protocol declares %d", len(handlers), len(declared))
	}
}
