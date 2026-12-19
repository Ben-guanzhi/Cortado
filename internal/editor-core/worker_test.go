package core

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// These pin the cancellation contract the component relies on (P1-3): an edit
// callback and the close path run on different goroutines, so Request and Stop
// race by design, and shutdown must never panic or block.

// TestRequestRacingStopNeverPanics is the regression for a real panic: Stop used
// to close the request channel, so a Request that lost the send race panicked
// with "send on closed channel".
func TestRequestRacingStopNeverPanics(t *testing.T) {
	for round := 0; round < 20; round++ {
		worker := StartHighlightWorker(func(HighlightResult, uint64, error) {})
		var senders sync.WaitGroup
		start := make(chan struct{})
		for index := 0; index < 4; index++ {
			senders.Add(1)
			go func() {
				defer senders.Done()
				<-start
				for attempt := 0; attempt < 200; attempt++ {
					worker.Request(HighlightRequest{Context: context.Background(), Version: uint64(attempt)})
				}
			}()
		}
		stopped := make(chan struct{})
		go func() {
			close(start)
			worker.Stop()
			close(stopped)
		}()
		select {
		case <-stopped:
		case <-time.After(5 * time.Second):
			t.Fatal("Stop blocked with senders racing it")
		}
		senders.Wait()
	}
}

// TestRequestAfterStopIsANoOp proves a stale edit callback cannot revive the
// worker or block on it.
func TestRequestAfterStopIsANoOp(t *testing.T) {
	var calls atomic.Int32
	worker := StartHighlightWorker(func(HighlightResult, uint64, error) { calls.Add(1) })
	worker.Stop()
	done := make(chan struct{})
	go func() {
		defer close(done)
		for index := 0; index < 100; index++ {
			worker.Request(HighlightRequest{Context: context.Background(), Version: uint64(index)})
		}
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Request blocked after Stop")
	}
	if got := calls.Load(); got != 0 {
		t.Fatalf("delivered %d results after Stop, want 0", got)
	}
}

// TestCanceledRequestIsNotTokenized is the edit-then-close race at the request
// level: the superseding cancel fires before the worker picks the request up, so
// no result may be delivered for it.
func TestCanceledRequestIsNotTokenized(t *testing.T) {
	var calls atomic.Int32
	worker := StartHighlightWorker(func(HighlightResult, uint64, error) { calls.Add(1) })
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	worker.Request(HighlightRequest{
		Context:  ctx,
		Version:  1,
		Language: LanguageJava,
		Source:   []byte("class Demo {}\n"),
	})
	// A live request after it proves the worker is still running, so the absence
	// of a delivery for the cancelled one is not just "nothing happened yet".
	worker.Request(HighlightRequest{
		Context:  context.Background(),
		Version:  2,
		Language: LanguageJava,
		Source:   []byte("class Demo { int x; }\n"),
	})
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if calls.Load() > 0 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	worker.Stop()
	if got := calls.Load(); got != 1 {
		t.Fatalf("delivered %d results, want exactly 1 (the live request)", got)
	}
}

// TestPendingRequestIsSuperseded pins the backpressure policy: one slot, newest
// wins, so a fast typist never queues a highlight backlog.
func TestPendingRequestIsSuperseded(t *testing.T) {
	delivered := make(chan uint64, 8)
	worker := StartHighlightWorker(func(_ HighlightResult, version uint64, _ error) {
		select {
		case delivered <- version:
		default:
		}
	})
	defer worker.Stop()
	// Occupy the worker so the next requests pile up in the single slot.
	worker.Request(HighlightRequest{
		Context:  context.Background(),
		Version:  1,
		Language: LanguageJava,
		Source:   []byte(strings.Repeat("class A {}\n", 20000)),
	})
	for version := uint64(2); version <= 10; version++ {
		worker.Request(HighlightRequest{
			Context:  context.Background(),
			Version:  version,
			Language: LanguageJava,
			Source:   []byte("class A {}\n"),
		})
	}
	var versions []uint64
	deadline := time.After(10 * time.Second)
	for len(versions) == 0 || versions[len(versions)-1] != 10 {
		select {
		case version := <-delivered:
			versions = append(versions, version)
		case <-deadline:
			t.Fatalf("delivered versions %v; the newest (10) never arrived", versions)
		}
	}
	if len(versions) > 2 {
		t.Fatalf("delivered versions %v; want the in-flight one plus the newest only", versions)
	}
}
