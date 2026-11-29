package cocaine

import (
	messaging "cocaine/internal"
	"context"
)

type Publisher interface {
	Publish(ctx context.Context, event messaging.Event) error
}

type Subscriber interface {
	Subscribe(
		ctx context.Context,
		topics []string,
		handler Handler,
	) error
}

type Handler func(context.Context, messaging.Event) error
