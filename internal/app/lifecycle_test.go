package app

import (
	"context"
	"errors"
	"sync"
	"testing"
)

func TestLifecycleClosesInOrderOnce(t *testing.T) {
	var mu sync.Mutex
	var order []string
	service := func(name string) NamedService {
		return NamedService{
			Name: name,
			Service: serviceFunc(func(context.Context) error {
				mu.Lock()
				order = append(order, name)
				mu.Unlock()
				return nil
			}),
		}
	}
	lifecycle := NewLifecycle(service("UI"), service("LSP"), service("Builder"))
	if err := lifecycle.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := lifecycle.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := len(order); got != 3 {
		t.Fatalf("Close called %d times, want 3", got)
	}
	for index, want := range []string{"UI", "LSP", "Builder"} {
		if order[index] != want {
			t.Fatalf("close order = %v", order)
		}
	}
}

func TestLifecycleContinuesAfterError(t *testing.T) {
	wantErr := errors.New("close failed")
	called := false
	lifecycle := NewLifecycle(
		NamedService{Name: "UI", Service: serviceFunc(func(context.Context) error { return wantErr })},
		NamedService{Name: "LSP", Service: serviceFunc(func(context.Context) error {
			called = true
			return nil
		})},
	)
	if err := lifecycle.Close(context.Background()); !errors.Is(err, wantErr) {
		t.Fatalf("Close() error = %v, want %v", err, wantErr)
	}
	if !called {
		t.Fatal("Close() stopped after the first service failed")
	}
}

func TestLifecycleUsesCanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	called := false
	lifecycle := NewLifecycle(NamedService{Name: "UI", Service: serviceFunc(func(context.Context) error {
		called = true
		return nil
	})})
	if err := lifecycle.Close(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("Close() error = %v, want context canceled", err)
	}
	if !called {
		t.Fatal("Close() did not attempt service cleanup")
	}
}

type serviceFunc func(context.Context) error

func (f serviceFunc) Close(ctx context.Context) error {
	return f(ctx)
}
