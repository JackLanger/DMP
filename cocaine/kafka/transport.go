// Package kafka implements messaging.Publisher and messaging.Subscriber on top
// of Kafka. It is the only package that knows about Kafka.
package kafka

import (
	"context"
	"errors"
	"sync"
	"time"

	"cocaine/messaging"

	kg "github.com/segmentio/kafka-go"
)

const eventIDHeader = "dmp-event-id"

// Option configures a Transport.
type Option func(*Transport)

// WithErrorHandler receives transport and handler errors.
func WithErrorHandler(fn func(error)) Option {
	return func(t *Transport) {
		if fn != nil {
			t.onError = fn
		}
	}
}

// WithStartAtLatest makes new consumer groups skip history. Useful for
// discovery, where old heartbeats are meaningless.
func WithStartAtLatest() Option {
	return func(t *Transport) { t.startOffset = kg.LastOffset }
}

// WithTopicSettings sets partitions and replication used when topics are
// created on subscribe. Defaults (1, 1) suit development only.
func WithTopicSettings(partitions, replication int) Option {
	return func(t *Transport) {
		if partitions > 0 && replication > 0 {
			t.partitions, t.replication = partitions, replication
		}
	}
}

// Transport maps Event.Topic to Kafka topics and Event.Publisher to the
// message key, which keeps one publisher's events ordered per partition.
// Every logical consumer must use its own groupID to receive all events.
type Transport struct {
	brokers     []string
	groupID     string
	startOffset int64
	partitions  int
	replication int
	onError     func(error)

	writer *kg.Writer
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

var (
	_ messaging.Publisher  = (*Transport)(nil)
	_ messaging.Subscriber = (*Transport)(nil)
)

func New(brokers []string, groupID string, opts ...Option) (*Transport, error) {
	if len(brokers) == 0 {
		return nil, errors.New("kafka: at least one broker required")
	}
	if groupID == "" {
		return nil, errors.New("kafka: consumer group id required")
	}
	t := &Transport{
		brokers:     brokers,
		groupID:     groupID,
		startOffset: kg.FirstOffset,
		partitions:  1,
		replication: 1,
		onError:     func(error) {},
	}
	for _, opt := range opts {
		opt(t)
	}
	t.ctx, t.cancel = context.WithCancel(context.Background())
	t.writer = &kg.Writer{
		Addr:                   kg.TCP(brokers...),
		Balancer:               &kg.Hash{},
		AllowAutoTopicCreation: true,
		RequiredAcks:           kg.RequireAll,
	}
	return t, nil
}

func (t *Transport) Publish(ctx context.Context, event messaging.Event) error {
	if event.Topic == "" {
		return messaging.ErrEmptyTopic
	}
	msg := kg.Message{Topic: event.Topic, Key: []byte(event.Publisher), Value: event.Payload}
	if event.ID != "" {
		msg.Headers = []kg.Header{{Key: eventIDHeader, Value: []byte(event.ID)}}
	}
	return t.writer.WriteMessages(ctx, msg)
}

// Subscribe starts consuming in the background and returns immediately. The
// subscription ends when ctx is cancelled or the transport is closed. Failed
// handlers are reported and retried before fetching another message. Offsets
// are committed only after the handler succeeds.
func (t *Transport) Subscribe(ctx context.Context, topics []string, handler messaging.Handler) error {
	if handler == nil {
		return messaging.ErrNilHandler
	}
	if len(topics) == 0 {
		return messaging.ErrNoTopics
	}
	if t.ctx.Err() != nil {
		return messaging.ErrClosed
	}

	t.ensureTopics(ctx, topics)

	subCtx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(t.ctx, cancel)
	reader := kg.NewReader(kg.ReaderConfig{
		Brokers:     t.brokers,
		GroupID:     t.groupID,
		GroupTopics: topics,
		StartOffset: t.startOffset,
		MaxWait:     500 * time.Millisecond,

		WatchPartitionChanges: true,
	})

	t.wg.Add(1)
	go func() {
		defer t.wg.Done()
		defer cancel()
		defer stop()
		defer reader.Close()
		t.consume(subCtx, reader, handler)
	}()
	return nil
}

type messageReader interface {
	FetchMessage(context.Context) (kg.Message, error)
	CommitMessages(context.Context, ...kg.Message) error
}

func (t *Transport) consume(ctx context.Context, reader messageReader, handler messaging.Handler) {
	for ctx.Err() == nil {
		m, err := reader.FetchMessage(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			t.onError(err)
			if !waitForRetry(ctx) {
				return
			}
			continue
		}
		for ctx.Err() == nil {
			if err := handler(ctx, toEvent(m)); err != nil {
				if ctx.Err() != nil {
					return
				}
				t.onError(err)
				if !waitForRetry(ctx) {
					return
				}
				continue
			}
			if ctx.Err() == nil {
				if err := reader.CommitMessages(ctx, m); err != nil && ctx.Err() == nil {
					t.onError(err)
				}
			}
			break
		}
	}
}

func waitForRetry(ctx context.Context) bool {
	timer := time.NewTimer(time.Second)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}

// ensureTopics creates missing topics so a consumer can join before the first
// publisher exists. Failures are reported; the topics may exist already.
func (t *Transport) ensureTopics(ctx context.Context, topics []string) {
	specs := make([]kg.TopicConfig, len(topics))
	for i, name := range topics {
		specs[i] = kg.TopicConfig{Topic: name, NumPartitions: t.partitions, ReplicationFactor: t.replication}
	}
	client := &kg.Client{Addr: kg.TCP(t.brokers...), Timeout: 10 * time.Second}
	resp, err := client.CreateTopics(ctx, &kg.CreateTopicsRequest{Topics: specs})
	if err != nil {
		t.onError(err)
		return
	}
	for _, err := range resp.Errors {
		if err != nil && !errors.Is(err, kg.TopicAlreadyExists) {
			t.onError(err)
		}
	}
}

// Close stops all subscriptions and flushes pending writes.
func (t *Transport) Close() error {
	t.cancel()
	t.wg.Wait()
	return t.writer.Close()
}

func toEvent(m kg.Message) messaging.Event {
	ev := messaging.Event{Topic: m.Topic, Publisher: string(m.Key), Payload: m.Value}
	for _, h := range m.Headers {
		if h.Key == eventIDHeader {
			ev.ID = string(h.Value)
		}
	}
	return ev
}
