package event

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestPublishToMatchingSubscriber(t *testing.T) {
	bus := New(2)
	defer bus.Close(context.Background())

	files, err := bus.Subscribe(context.Background(), FileSaved)
	if err != nil {
		t.Fatal(err)
	}
	defer files.Unsubscribe()
	git, err := bus.Subscribe(context.Background(), GitStatusChanged)
	if err != nil {
		t.Fatal(err)
	}
	defer git.Unsubscribe()

	want := Event{Type: FileSaved, Payload: "App.java"}
	if err := bus.Publish(context.Background(), want); err != nil {
		t.Fatalf("Publish() error = %v", err)
	}
	got := receiveEvent(t, files.Events)
	if got.Type != want.Type || got.Payload != want.Payload {
		t.Fatalf("received event = %#v, want %#v", got, want)
	}
	if got.Time.IsZero() {
		t.Fatal("Publish() did not set the event timestamp")
	}
	assertNoEvent(t, git.Events)
}

func TestSubscribeWithoutTypesReceivesAllEvents(t *testing.T) {
	bus := New(1)
	defer bus.Close(context.Background())
	subscription, err := bus.Subscribe(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if err := bus.Publish(context.Background(), Event{Type: BuildOutput}); err != nil {
		t.Fatal(err)
	}
	if event := receiveEvent(t, subscription.Events); event.Type != BuildOutput {
		t.Fatalf("received type = %v, want BuildOutput", event.Type)
	}
}

func TestUnsubscribeIsIdempotentAndClosesChannel(t *testing.T) {
	bus := New(1)
	subscription, err := bus.Subscribe(context.Background(), FileSaved)
	if err != nil {
		t.Fatal(err)
	}
	subscription.Unsubscribe()
	subscription.Unsubscribe()
	assertChannelClosed(t, subscription.Events)
	if err := bus.Publish(context.Background(), Event{Type: FileSaved}); err != nil {
		t.Fatalf("Publish() after unsubscribe error = %v", err)
	}
}

func TestSubscriptionContextCancellation(t *testing.T) {
	bus := New(1)
	defer bus.Close(context.Background())
	ctx, cancel := context.WithCancel(context.Background())
	subscription, err := bus.Subscribe(ctx, FileSaved)
	if err != nil {
		t.Fatal(err)
	}
	defer subscription.Unsubscribe()
	cancel()
	assertChannelClosed(t, subscription.Events)
}

func TestPublishCancellationUnblocksFullSubscriber(t *testing.T) {
	bus := New(1)
	defer bus.Close(context.Background())
	subscription, err := bus.Subscribe(context.Background(), FileSaved)
	if err != nil {
		t.Fatal(err)
	}
	defer subscription.Unsubscribe()
	if err := bus.Publish(context.Background(), Event{Type: FileSaved}); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	result := make(chan error, 1)
	go func() {
		result <- bus.Publish(ctx, Event{Type: FileSaved})
	}()
	cancel()
	if err := receiveError(t, result); !errors.Is(err, context.Canceled) {
		t.Fatalf("Publish() error = %v, want context canceled", err)
	}
}

func TestPublishCancellationWithMultipleSubscribers(t *testing.T) {
	bus := New(1)
	defer bus.Close(context.Background())
	first, err := bus.Subscribe(context.Background(), FileSaved)
	if err != nil {
		t.Fatal(err)
	}
	second, err := bus.Subscribe(context.Background(), FileSaved)
	if err != nil {
		t.Fatal(err)
	}
	if err := bus.Publish(context.Background(), Event{Type: FileSaved}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	result := make(chan error, 1)
	go func() { result <- bus.Publish(ctx, Event{Type: FileSaved}) }()
	cancel()
	if err := receiveError(t, result); !errors.Is(err, context.Canceled) {
		t.Fatalf("Publish() error = %v, want context canceled", err)
	}
	first.Unsubscribe()
	second.Unsubscribe()
}

func TestCloseUnblocksPublisherAndClosesSubscriptions(t *testing.T) {
	bus := New(1)
	subscription, err := bus.Subscribe(context.Background(), FileSaved)
	if err != nil {
		t.Fatal(err)
	}
	if err := bus.Publish(context.Background(), Event{Type: FileSaved}); err != nil {
		t.Fatal(err)
	}

	result := make(chan error, 1)
	go func() {
		result <- bus.Publish(context.Background(), Event{Type: FileSaved})
	}()
	if err := bus.Close(context.Background()); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	if err := receiveError(t, result); err != nil && !errors.Is(err, ErrClosed) {
		t.Fatalf("blocked Publish() error = %v", err)
	}
	assertChannelClosed(t, subscription.Events)
	if err := bus.Close(context.Background()); err != nil {
		t.Fatalf("second Close() error = %v", err)
	}
	if err := bus.Publish(context.Background(), Event{Type: FileSaved}); !errors.Is(err, ErrClosed) {
		t.Fatalf("Publish() error = %v, want ErrClosed", err)
	}
	if _, err := bus.Subscribe(context.Background()); !errors.Is(err, ErrClosed) {
		t.Fatalf("Subscribe() error = %v, want ErrClosed", err)
	}
}

func TestCloseWithCanceledContextStillCloses(t *testing.T) {
	bus := New(1)
	subscription, err := bus.Subscribe(context.Background(), FileSaved)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := bus.Close(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("Close() error = %v, want context canceled", err)
	}
	assertChannelClosed(t, subscription.Events)
}

func TestSubscribeWithCanceledContext(t *testing.T) {
	bus := New(1)
	defer bus.Close(context.Background())
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := bus.Subscribe(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("Subscribe() error = %v, want context canceled", err)
	}
}

func receiveEvent(t *testing.T, events <-chan Event) Event {
	t.Helper()
	select {
	case event, ok := <-events:
		if !ok {
			t.Fatal("event channel closed unexpectedly")
		}
		return event
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for event")
		return Event{}
	}
}

func receiveError(t *testing.T, result <-chan error) error {
	t.Helper()
	select {
	case err := <-result:
		return err
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for operation")
		return nil
	}
}

func assertNoEvent(t *testing.T, events <-chan Event) {
	t.Helper()
	select {
	case event := <-events:
		t.Fatalf("unexpected event: %#v", event)
	default:
	}
}

func assertChannelClosed(t *testing.T, events <-chan Event) {
	t.Helper()
	timeout := time.After(time.Second)
	for {
		select {
		case _, ok := <-events:
			if !ok {
				return
			}
		case <-timeout:
			t.Fatal("timed out waiting for event channel to close")
		}
	}
}
