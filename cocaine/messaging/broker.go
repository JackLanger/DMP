package messaging

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"sync"
)

var (
	ErrClosed       = errors.New("messaging: broker closed")
	ErrNoTopics     = errors.New("messaging: at least one topic required")
	ErrNilHandler   = errors.New("messaging: handler must not be nil")
	ErrEmptyTopic   = errors.New("messaging: topic must not be empty")
	defaultBuffer   = 64
	noopErrorHandle = func(Event, error) {}
)

// Option configures a Broker.
type Option func(*Broker)

// WithBufferSize sets the per-subscription queue size. A full queue applies
// backpressure to Publish, bounded by the publisher's context.
func WithBufferSize(n int) Option {
	return func(b *Broker) {
		if n > 0 {
			b.buffer = n
		}
	}
}

// WithErrorHandler receives errors (and recovered panics) returned by handlers.
func WithErrorHandler(fn func(Event, error)) Option {
	return func(b *Broker) {
		if fn != nil {
			b.onError = fn
		}
	}
}

// Broker is an in-process Publisher and Subscriber. Producers only publish
// events; each subscription owns its handler and consumes at its own pace.
type Broker struct {
	buffer  int
	onError func(Event, error)

	mu     sync.RWMutex
	closed bool
	topics map[string][]*subscription
	wg     sync.WaitGroup
}

var (
	_ Publisher  = (*Broker)(nil)
	_ Subscriber = (*Broker)(nil)
)

func NewBroker(opts ...Option) *Broker {
	b := &Broker{
		buffer:  defaultBuffer,
		onError: noopErrorHandle,
		topics:  make(map[string][]*subscription),
	}
	for _, opt := range opts {
		opt(b)
	}
	return b
}

type subscription struct {
	ctx     context.Context
	cancel  context.CancelFunc
	topics  []string
	handler Handler
	queue   chan Event
}

// Subscribe registers handler for topics and returns immediately. The
// subscription ends when ctx is cancelled or the broker is closed.
func (b *Broker) Subscribe(ctx context.Context, topics []string, handler Handler) error {
	if handler == nil {
		return ErrNilHandler
	}
	if len(topics) == 0 {
		return ErrNoTopics
	}
	if slices.Contains(topics, "") {
		return ErrEmptyTopic
	}

	subCtx, cancel := context.WithCancel(ctx)
	s := &subscription{
		ctx:     subCtx,
		cancel:  cancel,
		topics:  slices.Compact(slices.Sorted(slices.Values(topics))),
		handler: handler,
		queue:   make(chan Event, b.buffer),
	}

	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		cancel()
		return ErrClosed
	}
	for _, t := range s.topics {
		b.topics[t] = append(b.topics[t], s)
	}
	b.wg.Add(1)
	b.mu.Unlock()

	go b.run(s)
	return nil
}

func (b *Broker) run(s *subscription) {
	defer b.wg.Done()
	defer b.remove(s)
	for {
		select {
		case <-s.ctx.Done():
			return
		case ev := <-s.queue:
			b.deliver(s, ev)
		}
	}
}

func (b *Broker) deliver(s *subscription, ev Event) {
	defer func() {
		if r := recover(); r != nil {
			b.onError(ev, fmt.Errorf("messaging: handler panic: %v", r))
		}
	}()
	if err := s.handler(s.ctx, ev); err != nil {
		b.onError(ev, err)
	}
}

func (b *Broker) remove(s *subscription) {
	s.cancel()
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, t := range s.topics {
		subs := slices.DeleteFunc(slices.Clone(b.topics[t]), func(o *subscription) bool { return o == s })
		if len(subs) == 0 {
			delete(b.topics, t)
		} else {
			b.topics[t] = subs
		}
	}
}

// Publish fans the event out to every subscription on event.Topic. Each
// subscriber receives its own copy of the payload. An ID is generated when
// the event has none.
func (b *Broker) Publish(ctx context.Context, event Event) error {
	if event.Topic == "" {
		return ErrEmptyTopic
	}
	if event.ID == "" {
		id, err := newID()
		if err != nil {
			return err
		}
		event.ID = id
	}

	b.mu.RLock()
	if b.closed {
		b.mu.RUnlock()
		return ErrClosed
	}
	targets := slices.Clone(b.topics[event.Topic])
	b.mu.RUnlock()

	for _, s := range targets {
		ev := event
		ev.Payload = slices.Clone(event.Payload)
		select {
		case s.queue <- ev:
		case <-s.ctx.Done():
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

// Close ends all subscriptions and waits for in-flight handlers to return.
func (b *Broker) Close() error {
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return nil
	}
	b.closed = true
	var all []*subscription
	for _, subs := range b.topics {
		all = append(all, subs...)
	}
	b.mu.Unlock()

	for _, s := range all {
		s.cancel()
	}
	b.wg.Wait()
	return nil
}

func newID() (string, error) {
	var buf [16]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf[:]), nil
}
