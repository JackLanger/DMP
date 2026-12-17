package messaging

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

func recv(t *testing.T, ch <-chan Event) Event {
	t.Helper()
	select {
	case ev := <-ch:
		return ev
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for event")
		return Event{}
	}
}

func collect(ch chan<- Event) Handler {
	return func(_ context.Context, ev Event) error {
		ch <- ev
		return nil
	}
}

func TestFanOutAndTopicFiltering(t *testing.T) {
	b := NewBroker()
	defer b.Close()
	ctx := context.Background()

	a, c, other := make(chan Event, 1), make(chan Event, 1), make(chan Event, 1)
	// a subscribes to the same topic twice and must still get one copy
	if err := b.Subscribe(ctx, []string{"file.uploaded", "file.uploaded"}, collect(a)); err != nil {
		t.Fatal(err)
	}
	if err := b.Subscribe(ctx, []string{"file.uploaded"}, collect(c)); err != nil {
		t.Fatal(err)
	}
	if err := b.Subscribe(ctx, []string{"file.deleted"}, collect(other)); err != nil {
		t.Fatal(err)
	}

	payload := []byte("hello")
	if err := b.Publish(ctx, Event{Topic: "file.uploaded", Publisher: "fs", Payload: payload}); err != nil {
		t.Fatal(err)
	}
	payload[0] = 'X' // later mutation by the producer must not leak into consumers

	for _, ch := range []chan Event{a, c} {
		ev := recv(t, ch)
		if ev.ID == "" || ev.Topic != "file.uploaded" || string(ev.Payload) != "hello" {
			t.Fatalf("unexpected event %+v", ev)
		}
	}
	select {
	case ev := <-a:
		t.Fatalf("duplicate delivery %+v", ev)
	case ev := <-other:
		t.Fatalf("delivered to wrong topic %+v", ev)
	case <-time.After(50 * time.Millisecond):
	}
}

func TestCancelledSubscriptionStopsReceiving(t *testing.T) {
	b := NewBroker()
	defer b.Close()

	subCtx, cancel := context.WithCancel(context.Background())
	var calls atomic.Int32
	done, started := make(chan struct{}), make(chan struct{})
	err := b.Subscribe(subCtx, []string{"t"}, func(ctx context.Context, _ Event) error {
		calls.Add(1)
		close(started)
		<-ctx.Done() // handler sees the subscriber's context
		close(done)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := b.Publish(context.Background(), Event{Topic: "t"}); err != nil {
		t.Fatal(err)
	}
	<-started
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("handler context not cancelled")
	}

	deadline := time.Now().Add(2 * time.Second)
	for {
		b.mu.RLock()
		n := len(b.topics)
		b.mu.RUnlock()
		if n == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("subscription not removed")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if err := b.Publish(context.Background(), Event{Topic: "t"}); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 1 {
		t.Fatalf("calls = %d, want 1", calls.Load())
	}
}

func TestHandlerErrorsAndPanicsAreReported(t *testing.T) {
	errs := make(chan error, 2)
	b := NewBroker(WithErrorHandler(func(_ Event, err error) { errs <- err }))
	defer b.Close()
	ctx := context.Background()

	boom := errors.New("boom")
	_ = b.Subscribe(ctx, []string{"err"}, func(context.Context, Event) error { return boom })
	_ = b.Subscribe(ctx, []string{"panic"}, func(context.Context, Event) error { panic("bad") })
	ok := make(chan Event, 1)
	_ = b.Subscribe(ctx, []string{"ok"}, collect(ok))

	_ = b.Publish(ctx, Event{Topic: "err"})
	_ = b.Publish(ctx, Event{Topic: "panic"})
	if e := <-errs; e == nil {
		t.Fatal("expected error")
	}
	if e := <-errs; e == nil {
		t.Fatal("expected panic error")
	}
	_ = b.Publish(ctx, Event{Topic: "ok"})
	recv(t, ok) // broker keeps working after handler failures
}

func TestPublishBackpressureHonoursPublisherContext(t *testing.T) {
	b := NewBroker(WithBufferSize(1))
	defer b.Close()

	release := make(chan struct{})
	started := make(chan struct{}, 1)
	_ = b.Subscribe(context.Background(), []string{"t"}, func(context.Context, Event) error {
		select {
		case started <- struct{}{}:
		default:
		}
		<-release
		return nil
	})
	defer close(release)

	_ = b.Publish(context.Background(), Event{Topic: "t"}) // picked up by handler
	<-started
	_ = b.Publish(context.Background(), Event{Topic: "t"}) // fills the queue

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if err := b.Publish(ctx, Event{Topic: "t"}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want deadline exceeded", err)
	}
}

func TestValidationAndClose(t *testing.T) {
	b := NewBroker()
	ctx := context.Background()
	h := func(context.Context, Event) error { return nil }

	if err := b.Subscribe(ctx, nil, h); !errors.Is(err, ErrNoTopics) {
		t.Fatalf("err = %v", err)
	}
	if err := b.Subscribe(ctx, []string{"a"}, nil); !errors.Is(err, ErrNilHandler) {
		t.Fatalf("err = %v", err)
	}
	if err := b.Subscribe(ctx, []string{""}, h); !errors.Is(err, ErrEmptyTopic) {
		t.Fatalf("err = %v", err)
	}
	if err := b.Publish(ctx, Event{}); !errors.Is(err, ErrEmptyTopic) {
		t.Fatalf("err = %v", err)
	}

	_ = b.Subscribe(ctx, []string{"a"}, h)
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	if err := b.Publish(ctx, Event{Topic: "a"}); !errors.Is(err, ErrClosed) {
		t.Fatalf("err = %v", err)
	}
	if err := b.Subscribe(ctx, []string{"a"}, h); !errors.Is(err, ErrClosed) {
		t.Fatalf("err = %v", err)
	}
}
