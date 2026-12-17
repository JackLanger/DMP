// Package discovery layers runtime service registration on top of messaging.
// Services announce themselves with heartbeats; consumers build their own
// projection. There is no registration handshake and no central registry.
package discovery

const (
	TopicHeartbeat    = "dmp.discovery.v1.heartbeat"
	TopicUnregistered = "dmp.discovery.v1.unregistered"
)

// View describes how a consumer can expose a capability's service-owned UI.
type View struct {
	Version uint32 `json:"version"`
	Kind    string `json:"kind"`
	URL     string `json:"url"`
}

// Capability is opaque discovery metadata, not an invocation protocol.
type Capability struct {
	Name string `json:"name"`
	View View   `json:"view"`
}
