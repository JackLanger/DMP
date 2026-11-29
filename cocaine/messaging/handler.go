package messaging

import "context"

type Handler func(context.Context, Event) error
