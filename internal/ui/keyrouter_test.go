package ui

import (
	"context"
	"errors"
	"testing"
	"time"

	"gide/internal/event"
	"github.com/gdamore/tcell/v2"
)

func TestKeyRouterPublishesActions(t *testing.T) {
	bus := event.New(16)
	defer bus.Close(context.Background())
	subscription, err := bus.Subscribe(context.Background(), event.ActionRequested)
	if err != nil {
		t.Fatal(err)
	}
	defer subscription.Unsubscribe()
	router := NewKeyRouter(bus)
	if _, ok := router.bindings[Key{Key: tcell.KeyCtrlS}]; !ok {
		t.Fatalf("default Ctrl+S binding missing: %#v", router.bindings)
	}

	tests := []struct {
		name string
		key  *tcell.EventKey
		want Action
	}{
		{name: "save", key: tcell.NewEventKey(tcell.KeyCtrlS, 0, tcell.ModNone), want: Save},
		{name: "close", key: tcell.NewEventKey(tcell.KeyCtrlW, 0, tcell.ModNone), want: Close},
		{name: "push", key: tcell.NewEventKey(tcell.KeyCtrlP, 0, tcell.ModNone), want: Push},
		{name: "pull", key: tcell.NewEventKey(tcell.KeyCtrlP, 0, tcell.ModShift), want: Pull},
		{name: "definition", key: tcell.NewEventKey(tcell.KeyF3, 0, tcell.ModNone), want: GotoDefinition},
		{name: "completion", key: tcell.NewEventKey(tcell.KeyCtrlSpace, 0, tcell.ModNone), want: Completion},
		{name: "search", key: tcell.NewEventKey(tcell.KeyCtrlF, 0, tcell.ModNone), want: SearchReplace},
		{name: "rune search", key: tcell.NewEventKey(tcell.KeyRune, 'f', tcell.ModCtrl), want: SearchReplace},
		{name: "tree", key: tcell.NewEventKey(tcell.KeyCtrlB, 0, tcell.ModNone), want: ToggleTree},
		{name: "rune tree", key: tcell.NewEventKey(tcell.KeyRune, 'b', tcell.ModCtrl), want: ToggleTree},
		{name: "build", key: tcell.NewEventKey(tcell.KeyF9, 0, tcell.ModCtrl), want: Build},
		{name: "resolve", key: tcell.NewEventKey(tcell.KeyF9, 0, tcell.ModCtrl|tcell.ModShift), want: ResolveDependencies},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			routed, err := router.Route(context.Background(), test.key)
			if err != nil {
				t.Fatal(err)
			}
			if routed != nil {
				t.Fatal("mapped key was not consumed")
			}
			select {
			case got := <-subscription.Events:
				action, ok := got.Payload.(Action)
				if !ok || action != test.want {
					t.Fatalf("action = %#v, want %v", got.Payload, test.want)
				}
				if got.Type != event.ActionRequested || got.Time.IsZero() {
					t.Fatalf("event metadata = %#v", got)
				}
			case <-time.After(time.Second):
				t.Fatal("action event was not published")
			}
		})
	}
}

func TestKeyRouterPassesThroughUnhandledKeys(t *testing.T) {
	bus := event.New(1)
	defer bus.Close(context.Background())
	router := NewKeyRouter(bus)
	key := tcell.NewEventKey(tcell.KeyRune, 'x', tcell.ModNone)
	routed, err := router.Route(context.Background(), key)
	if err != nil {
		t.Fatal(err)
	}
	if routed != key {
		t.Fatal("unhandled key should pass through unchanged")
	}
}

func TestKeyRouterHonorsCancellation(t *testing.T) {
	bus := event.New(1)
	defer bus.Close(context.Background())
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	key := tcell.NewEventKey(tcell.KeyCtrlS, 0, tcell.ModNone)
	routed, err := NewKeyRouter(bus).Route(ctx, key)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("Route() error = %v", err)
	}
	if routed != key {
		t.Fatal("failed route should return the original key")
	}
}

func TestKeyRouterRequiresBus(t *testing.T) {
	key := tcell.NewEventKey(tcell.KeyCtrlB, 0, tcell.ModNone)
	if _, err := NewKeyRouter(nil).Route(context.Background(), key); err == nil {
		t.Fatal("Route() should reject a missing event bus")
	}
}
