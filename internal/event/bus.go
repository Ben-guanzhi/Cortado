package event

import (
	"context"
	"errors"
	"sync"
	"time"
)

var ErrClosed = errors.New("event bus is closed")

type EventType uint16

const (
	ProjectOpened EventType = iota + 1
	FileSaved
	GitStatusChanged
	GitOperationProgress
	DiagnosticsUpdated
	BuildOutput
	BuildStateChanged
	LSPStateChanged
	RunStateChanged
	RunOutput
	ThemeChanged
	ActionRequested
)

type Event struct {
	Type    EventType
	Payload any
	Time    time.Time
}

type Subscription struct {
	Events      <-chan Event
	unsubscribe func()
}

func (s *Subscription) Unsubscribe() {
	if s != nil && s.unsubscribe != nil {
		s.unsubscribe()
	}
}

type Bus struct {
	mu          sync.Mutex
	closed      bool
	capacity    int
	subscribers map[*subscriber]struct{}
}

type subscriber struct {
	events chan Event
	done   chan struct{}
	active sync.WaitGroup
	once   sync.Once
	types  map[EventType]struct{}
	all    bool
}

func New(capacity int) *Bus {
	if capacity <= 0 {
		capacity = 64
	}
	return &Bus{
		capacity:    capacity,
		subscribers: make(map[*subscriber]struct{}),
	}
}

func (b *Bus) Subscribe(ctx context.Context, types ...EventType) (*Subscription, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	sub := &subscriber{
		events: make(chan Event, b.capacity),
		done:   make(chan struct{}),
		types:  make(map[EventType]struct{}, len(types)),
		all:    len(types) == 0,
	}
	for _, eventType := range types {
		sub.types[eventType] = struct{}{}
	}

	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return nil, ErrClosed
	}
	b.subscribers[sub] = struct{}{}
	b.mu.Unlock()

	go func() {
		select {
		case <-ctx.Done():
			b.remove(sub)
		case <-sub.done:
		}
	}()

	return &Subscription{
		Events:      sub.events,
		unsubscribe: func() { b.remove(sub) },
	}, nil
}

func (b *Bus) Publish(ctx context.Context, event Event) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if event.Time.IsZero() {
		event.Time = time.Now()
	}

	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return ErrClosed
	}
	targets := make([]*subscriber, 0, len(b.subscribers))
	for sub := range b.subscribers {
		if sub.all {
			targets = append(targets, sub)
			continue
		}
		if _, ok := sub.types[event.Type]; ok {
			targets = append(targets, sub)
		}
	}
	for _, sub := range targets {
		sub.active.Add(1)
	}
	b.mu.Unlock()

	for index, sub := range targets {
		select {
		case <-ctx.Done():
			sub.active.Done()
			for _, remaining := range targets[index+1:] {
				remaining.active.Done()
			}
			return ctx.Err()
		case <-sub.done:
		case sub.events <- event:
		}
		sub.active.Done()
	}
	return nil
}

func (b *Bus) Close(ctx context.Context) error {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return nil
	}
	b.closed = true
	subscribers := make([]*subscriber, 0, len(b.subscribers))
	for sub := range b.subscribers {
		subscribers = append(subscribers, sub)
	}
	b.mu.Unlock()

	for _, sub := range subscribers {
		sub.stop()
	}
	return ctx.Err()
}

func (b *Bus) remove(sub *subscriber) {
	b.mu.Lock()
	delete(b.subscribers, sub)
	b.mu.Unlock()
	sub.stop()
}

func (s *subscriber) stop() {
	s.once.Do(func() {
		close(s.done)
		s.active.Wait()
		close(s.events)
	})
}
