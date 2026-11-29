package messaging

type Event struct {
	ID        string
	Topic     string
	Publisher string
	Payload   []byte
}
