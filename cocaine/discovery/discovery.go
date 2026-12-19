// Package discovery layers runtime service registration on top of messaging.
// Services push complete snapshots in heartbeats; Registry maintains a local
// catalogue from those events. There is no registration handshake or central
// authoritative registry.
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
