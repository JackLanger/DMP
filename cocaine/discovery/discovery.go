// Package discovery layers runtime service registration on top of messaging.
// Services announce themselves with heartbeats; consumers build their own
// projection. There is no registration handshake and no central registry.
package discovery

const (
	TopicHeartbeat    = "dmp.discovery.v1.heartbeat"
	TopicUnregistered = "dmp.discovery.v1.unregistered"
)
