package messaging

import "context"

// Handler processes one event. It is supplied by the consumer and runs with
// the subscription's context.
type Handler func(context.Context, Event) error
