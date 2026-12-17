//go:build integration

package kafka

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"cocaine/discovery"
	"cocaine/messaging"
)

func TestFailedMessageRetriesAndRemainsUncommittedOnRestart(t *testing.T) {
	raw := os.Getenv("COCAINE_KAFKA_BROKERS")
	if raw == "" {
		t.Skip("COCAINE_KAFKA_BROKERS not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	id := suffix(t)
	brokers := strings.Split(raw, ",")
	group, topic := "retry-"+id, "retry."+id
	consumer := testTransport(t, brokers, group)
	producer := testTransport(t, brokers, "retry-producer-"+id)
	attempts := make(chan string, 4)
	if err := consumer.Subscribe(ctx, []string{topic}, func(_ context.Context, event messaging.Event) error {
		attempts <- string(event.Payload)
		return errors.New("temporary failure")
	}); err != nil {
		t.Fatal(err)
	}
	for _, payload := range []string{"first", "second"} {
		if err := producer.Publish(ctx, messaging.Event{Topic: topic, Publisher: "test", Payload: []byte(payload)}); err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 2; i++ {
		select {
		case got := <-attempts:
			if got != "first" {
				t.Fatalf("attempt %d = %q, want first", i+1, got)
			}
		case <-ctx.Done():
			t.Fatal("timed out waiting for retry:", ctx.Err())
		}
	}
	if err := consumer.Close(); err != nil {
		t.Fatal(err)
	}

	restarted := testTransport(t, brokers, group)
	events := subscribe(t, ctx, restarted, topic)
	for _, want := range []string{"first", "second"} {
		if got := string(receive(t, ctx, events).Payload); got != want {
			t.Fatalf("received %q after restart, want %q", got, want)
		}
	}
}

// Run with: COCAINE_KAFKA_BROKERS=localhost:9092 go test -tags integration ./kafka
func TestDiscoveryOverKafka(t *testing.T) {
	brokers := strings.Split(os.Getenv("COCAINE_KAFKA_BROKERS"), ",")
	if brokers[0] == "" {
		t.Skip("COCAINE_KAFKA_BROKERS not set")
	}
	suffix := time.Now().Format("150405.000")
	errs := func(err error) { t.Log("transport error:", err) }

	consumer, err := New(brokers, "it-consumer-"+suffix, WithStartAtLatest(), WithErrorHandler(errs))
	if err != nil {
		t.Fatal(err)
	}
	defer consumer.Close()
	producer, err := New(brokers, "it-service-"+suffix, WithErrorHandler(errs))
	if err != nil {
		t.Fatal(err)
	}
	defer producer.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	reg := discovery.NewRegistry()
	if err := reg.Watch(ctx, consumer); err != nil {
		t.Fatal(err)
	}
	time.Sleep(5 * time.Second) // let the consumer group join before publishing

	r, err := discovery.NewRegistrar(producer, "it-service", []string{"it.task"}, discovery.WithInstanceID("it-1-"+suffix))
	if err != nil {
		t.Fatal(err)
	}
	runCtx, stop := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- r.Run(runCtx) }()

	wait := func(cond func() bool, what string) {
		t.Helper()
		for !cond() {
			if ctx.Err() != nil {
				t.Fatal("timed out waiting for", what)
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
	wait(func() bool { return len(reg.ByTask("it.task")) == 1 }, "registration")

	stop()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	wait(func() bool { return len(reg.ByTask("it.task")) == 0 }, "unregistration")
}
