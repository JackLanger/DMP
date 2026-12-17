package cocaine

import "cocaine/messaging"

type (
	Event      = messaging.Event
	Handler    = messaging.Handler
	Publisher  = messaging.Publisher
	Subscriber = messaging.Subscriber
	Broker     = messaging.Broker
	Option     = messaging.Option
)

var (
	NewBroker        = messaging.NewBroker
	WithBufferSize   = messaging.WithBufferSize
	WithErrorHandler = messaging.WithErrorHandler
	ErrClosed        = messaging.ErrClosed
)
