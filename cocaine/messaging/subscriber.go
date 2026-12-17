package messaging

import "context"

// Subscriber registers a consumer-owned Handler for the given topics.
// The subscription lives until ctx is cancelled; handler receives that ctx,
// never the producer's.
type Subscriber interface {
	Subscribe(ctx context.Context, topics []string, handler Handler) error
}
