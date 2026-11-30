package ui

import (
	"context"
	"errors"
	"sync"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

type terminal struct {
	application *tview.Application
	mu          sync.Mutex
	started     bool
	running     bool
	closing     bool
	active      sync.WaitGroup
	ready       chan struct{}
	done        chan struct{}
	err         error
}

var (
	errUINotRunning     = errors.New("UI is not running")
	errUIAlreadyStarted = errors.New("UI has already been started")
)

func newTerminal(application *tview.Application) *terminal {
	return &terminal{application: application}
}

func (a *terminal) Run(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	a.mu.Lock()
	if a.started {
		a.mu.Unlock()
		return errUIAlreadyStarted
	}
	a.started = true
	a.running = true
	a.ready = make(chan struct{})
	a.done = make(chan struct{})
	ready := a.ready
	done := a.done
	var readyOnce sync.Once
	a.application.SetBeforeDrawFunc(func(tcell.Screen) bool {
		readyOnce.Do(func() { close(ready) })
		return false
	})
	a.mu.Unlock()

	go func() {
		err := a.application.Run()
		a.mu.Lock()
		a.err = err
		a.running = false
		close(done)
		a.mu.Unlock()
	}()

	select {
	case <-ctx.Done():
		select {
		case <-ready:
			a.mu.Lock()
			a.closing = true
			a.mu.Unlock()
			a.active.Wait()
			a.application.Stop()
		case <-done:
		}
		<-done
		return ctx.Err()
	case <-done:
		a.mu.Lock()
		err := a.err
		a.mu.Unlock()
		return err
	}
}

func (a *terminal) Close(ctx context.Context) error {
	a.mu.Lock()
	if !a.running {
		a.mu.Unlock()
		return nil
	}
	if a.closing {
		done := a.done
		a.mu.Unlock()
		select {
		case <-done:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	ready := a.ready
	done := a.done
	a.mu.Unlock()

	select {
	case <-ready:
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
	a.mu.Lock()
	a.closing = true
	a.mu.Unlock()
	a.active.Wait()
	a.application.Stop()

	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (a *terminal) queueUpdate(ctx context.Context, update func()) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	a.mu.Lock()
	if !a.running || a.closing {
		a.mu.Unlock()
		return errUINotRunning
	}
	a.active.Add(1)
	a.mu.Unlock()
	defer a.active.Done()
	a.application.QueueUpdateDraw(update)
	return ctx.Err()
}
