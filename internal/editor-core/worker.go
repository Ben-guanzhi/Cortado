package core

import (
	"context"
	"sync"
)

// HighlightRequest asks the worker to tokenize one document version.
type HighlightRequest struct {
	Context  context.Context
	Version  uint64
	Language Language
	Source   []byte
	Disabled bool
}

type highlightOutput struct {
	lines   []HighlightLine
	changed []bool
	version uint64
	err     error
}

// HighlightWorker runs highlighting off the UI goroutine and delivers results
// through the apply callback. Stop must be called once when the owning
// component is closed; it never blocks on the UI goroutine.
type HighlightWorker struct {
	requests     chan HighlightRequest
	results      chan highlightOutput
	done         chan struct{}
	deliveryDone chan struct{}
	cancel       context.CancelFunc
	once         sync.Once
}

// StartHighlightWorker launches the worker. The apply callback runs on the
// delivery goroutine and must return promptly.
func StartHighlightWorker(apply func(HighlightResult, uint64, error)) *HighlightWorker {
	worker := &HighlightWorker{
		requests:     make(chan HighlightRequest, 1),
		results:      make(chan highlightOutput),
		done:         make(chan struct{}),
		deliveryDone: make(chan struct{}),
	}
	ctx, cancel := context.WithCancel(context.Background())
	worker.cancel = cancel
	go func() {
		defer close(worker.deliveryDone)
		for result := range worker.results {
			apply(HighlightResult{Lines: result.lines, Changed: result.changed}, result.version, result.err)
		}
	}()
	go func() {
		defer close(worker.done)
		defer close(worker.results)
		var highlighter Highlighter
		var language Language
		defer func() {
			if highlighter != nil {
				highlighter.Close()
			}
		}()
		emit := func(result HighlightResult, version uint64, err error) bool {
			select {
			case worker.results <- highlightOutput{lines: result.Lines, changed: result.Changed, version: version, err: err}:
				return true
			case <-ctx.Done():
				return false
			}
		}
		for {
			select {
			case <-ctx.Done():
				return
			case request := <-worker.requests:
				if request.Context.Err() != nil {
					continue
				}
				if request.Disabled || request.Language == "" {
					if highlighter != nil {
						highlighter.Reset()
					}
					if !emit(HighlightResult{}, request.Version, nil) {
						return
					}
					continue
				}
				if highlighter == nil || language != request.Language {
					if highlighter != nil {
						highlighter.Close()
					}
					var err error
					highlighter, err = NewHighlighter(request.Language)
					if err != nil {
						if !emit(HighlightResult{}, request.Version, err) {
							return
						}
						highlighter = nil
						continue
					}
					language = request.Language
				}
				result, err := highlighter.Highlight(request.Context, request.Source)
				if request.Context.Err() == nil && !emit(result, request.Version, err) {
					return
				}
			}
		}
	}()
	return worker
}

// Request replaces any pending request and queues req for tokenization.
// It never blocks the caller.
//
// Request races Stop by design: an edit callback and the close path can run on
// different goroutines. The channel is therefore never closed -- closing it
// turned the last send into "send on closed channel", which is a panic in the
// one place (shutdown) that must not panic. A stopped worker is detected through
// done instead, and every send selects on done so it cannot block after Stop.
func (w *HighlightWorker) Request(req HighlightRequest) {
	if w == nil {
		return
	}
	for {
		select {
		case <-w.done:
			return
		default:
		}
		select {
		case w.requests <- req:
			return
		case <-w.done:
			return
		default:
			// A pending request is superseded: drop it and queue the newest.
			select {
			case <-w.requests:
			default:
			}
		}
	}
}

// DeliveryDone is closed when the delivery goroutine has exited. Tests and
// lifecycle diagnostics use it to observe that pending result delivery
// finished after Stop.
func (w *HighlightWorker) DeliveryDone() <-chan struct{} {
	if w == nil {
		return nil
	}
	return w.deliveryDone
}

// Stop cancels the worker and waits for its goroutines to exit. It is
// idempotent and safe to race Request: the worker exits through its context,
// not through a channel close.
func (w *HighlightWorker) Stop() {
	if w == nil {
		return
	}
	w.once.Do(func() {
		w.cancel()
		// Delivery may be waiting for the UI goroutine that called Close.
		<-w.done
	})
}
