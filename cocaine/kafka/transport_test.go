package kafka

import (
	"context"
	"errors"
	"testing"
	"time"

	"cocaine/messaging"

	kg "github.com/segmentio/kafka-go"
)

type testReader struct {
	messages chan kg.Message
	fetches  chan struct{}
	commits  chan kg.Message
}

func (r *testReader) FetchMessage(ctx context.Context) (kg.Message, error) {
	r.fetches <- struct{}{}
	select {
	case m := <-r.messages:
		return m, nil
	case <-ctx.Done():
		return kg.Message{}, ctx.Err()
	}
}

func (r *testReader) CommitMessages(_ context.Context, messages ...kg.Message) error {
	r.commits <- messages[0]
	return nil
}

func TestConsumeRetriesBeforeCommittingOrFetchingNext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	reader := &testReader{
		messages: make(chan kg.Message, 2),
		fetches:  make(chan struct{}, 3),
		commits:  make(chan kg.Message, 2),
	}
	reader.messages <- kg.Message{Topic: "t", Offset: 1, Value: []byte("first")}
	reader.messages <- kg.Message{Topic: "t", Offset: 2, Value: []byte("second")}
	attempts := make(chan string, 3)
	release := make(chan struct{})
	reported := make(chan error, 1)
	tr := &Transport{onError: func(err error) { reported <- err }}
	boom := errors.New("handler failed")
	calls := 0
	done := make(chan struct{})
	go func() {
		defer close(done)
		tr.consume(ctx, reader, func(ctx context.Context, event messaging.Event) error {
			calls++
			attempts <- string(event.Payload)
			if calls == 1 {
				return boom
			}
			if calls == 2 {
				select {
				case <-release:
				case <-ctx.Done():
					return ctx.Err()
				}
			}
			return nil
		})
	}()
	defer func() { cancel(); <-done }()

	<-reader.fetches
	if got := <-attempts; got != "first" {
		t.Fatalf("first attempt = %q", got)
	}
	if err := <-reported; !errors.Is(err, boom) {
		t.Fatalf("reported error = %v", err)
	}
	select {
	case got := <-attempts:
		if got != "first" {
			t.Fatalf("retry = %q, want first", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("handler was not retried")
	}
	select {
	case m := <-reader.commits:
		t.Fatalf("committed before handler succeeded: %+v", m)
	case <-reader.fetches:
		t.Fatal("fetched another message before handler succeeded")
	default:
	}
	close(release)
	for _, offset := range []int64{1, 2} {
		select {
		case m := <-reader.commits:
			if m.Offset != offset {
				t.Fatalf("committed offset %d, want %d", m.Offset, offset)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("timed out waiting for commit of %d", offset)
		}
	}
}

func TestConsumeCancellationStopsFailedRetryWithoutCommit(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	reader := &testReader{
		messages: make(chan kg.Message, 1),
		fetches:  make(chan struct{}, 2),
		commits:  make(chan kg.Message, 1),
	}
	reader.messages <- kg.Message{Topic: "t", Offset: 1}
	reported := make(chan struct{})
	tr := &Transport{onError: func(error) { close(reported) }}
	done := make(chan struct{})
	go func() {
		defer close(done)
		tr.consume(ctx, reader, func(context.Context, messaging.Event) error {
			return errors.New("handler failed")
		})
	}()
	<-reported
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("retry did not stop on cancellation")
	}
	select {
	case m := <-reader.commits:
		t.Fatalf("committed failed message: %+v", m)
	default:
	}
}
