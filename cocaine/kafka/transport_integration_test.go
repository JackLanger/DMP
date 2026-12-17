//go:build integration

package kafka

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"cocaine/discovery"
)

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
