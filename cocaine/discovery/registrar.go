package discovery

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"slices"
	"sync"
	"time"

	"cocaine/messaging"

	discoveryv1 "cocaine/contracts/gen/discovery/v1"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"
)

const (
	DefaultInterval = 5 * time.Second
	unregisterWait  = 5 * time.Second
)

// RegistrarOption configures a Registrar.
type RegistrarOption func(*Registrar)

func WithInterval(d time.Duration) RegistrarOption {
	return func(r *Registrar) {
		if d >= time.Second {
			r.interval = d
		}
	}
}

func WithInstanceID(id string) RegistrarOption {
	return func(r *Registrar) {
		if id != "" {
			r.instanceID = id
		}
	}
}

// WithUIURL advertises the absolute http(s) URL of this service's UI.
func WithUIURL(u string) RegistrarOption {
	return func(r *Registrar) { r.uiURL = u }
}

// WithEndpoint advertises the absolute URL (scheme://host[:port]) at which
// other services call this instance, so consumers can resolve a task to an
// address. It is not exposed to Portal.
func WithEndpoint(u string) RegistrarOption {
	return func(r *Registrar) { r.endpoint = u }
}

// WithCapabilities sets the complete initial set of service-owned descriptors.
func WithCapabilities(capabilities ...Capability) RegistrarOption {
	return func(r *Registrar) { r.capabilities = slices.Clone(capabilities) }
}

// Registrar announces one running service instance with complete snapshots.
type Registrar struct {
	pub          messaging.Publisher
	serviceID    string
	instanceID   string
	interval     time.Duration
	uiURL        string
	endpoint     string
	capabilities []Capability

	mu     sync.Mutex
	tasks  []string
	notify chan struct{}
}

func NewRegistrar(pub messaging.Publisher, serviceID string, tasks []string, opts ...RegistrarOption) (*Registrar, error) {
	if pub == nil {
		return nil, errors.New("discovery: publisher required")
	}
	if serviceID == "" {
		return nil, errors.New("discovery: service id required")
	}
	r := &Registrar{
		pub:       pub,
		serviceID: serviceID,
		interval:  DefaultInterval,
		tasks:     normalize(tasks),
		notify:    make(chan struct{}, 1),
	}
	for _, opt := range opts {
		opt(r)
	}
	if r.uiURL != "" && validUIURL(r.uiURL) == "" {
		return nil, errors.New("discovery: ui url must be an absolute http(s) url")
	}
	if r.endpoint != "" && validEndpoint(r.endpoint) == "" {
		return nil, errors.New("discovery: endpoint must be an absolute url with scheme and host and no credentials")
	}
	if r.instanceID == "" {
		var b [4]byte
		if _, err := rand.Read(b[:]); err != nil {
			return nil, err
		}
		r.instanceID = serviceID + "-" + hex.EncodeToString(b[:])
	}
	return r, nil
}

func (r *Registrar) InstanceID() string { return r.instanceID }

// SetTasks replaces the advertised legacy tasks at runtime and triggers an
// immediate heartbeat so consumers see the change without waiting.
func (r *Registrar) SetTasks(tasks ...string) {
	r.mu.Lock()
	r.tasks = normalize(tasks)
	r.mu.Unlock()
	select {
	case r.notify <- struct{}{}:
	default:
	}
}

// SetCapabilities replaces the complete descriptor set and triggers a heartbeat.
func (r *Registrar) SetCapabilities(capabilities ...Capability) {
	r.mu.Lock()
	r.capabilities = slices.Clone(capabilities)
	r.mu.Unlock()
	select {
	case r.notify <- struct{}{}:
	default:
	}
}

// Run heartbeats until ctx is cancelled, then publishes ServiceUnregistered.
// Failed heartbeats are not fatal: the next tick retries, and consumers only
// mark the instance unavailable after their timeout.
func (r *Registrar) Run(ctx context.Context) error {
	ticker := time.NewTicker(r.interval)
	defer ticker.Stop()
	_ = r.heartbeat(ctx)
	for {
		select {
		case <-ctx.Done():
			return r.unregister()
		case <-ticker.C:
		case <-r.notify:
		}
		_ = r.heartbeat(ctx)
	}
}

func (r *Registrar) heartbeat(ctx context.Context) error {
	r.mu.Lock()
	tasks := slices.Clone(r.tasks)
	descriptors := slices.Clone(r.capabilities)
	r.mu.Unlock()
	capabilities := make([]*discoveryv1.Capability, 0, len(descriptors))
	for _, c := range descriptors {
		capabilities = append(capabilities, &discoveryv1.Capability{Name: c.Name, View: &discoveryv1.View{
			Version: c.View.Version, Kind: c.View.Kind, Url: c.View.URL,
		}})
	}
	return r.publish(ctx, TopicHeartbeat, &discoveryv1.ServiceHeartbeat{
		ServiceId:       r.serviceID,
		InstanceId:      r.instanceID,
		Timestamp:       timestamppb.Now(),
		AvailableTasks:  tasks,
		IntervalSeconds: uint32(r.interval / time.Second),
		UiUrl:           r.uiURL,
		Endpoint:        r.endpoint,
		Capabilities:    capabilities,
	})
}

func (r *Registrar) unregister() error {
	ctx, cancel := context.WithTimeout(context.Background(), unregisterWait)
	defer cancel()
	return r.publish(ctx, TopicUnregistered, &discoveryv1.ServiceUnregistered{
		ServiceId:  r.serviceID,
		InstanceId: r.instanceID,
		Timestamp:  timestamppb.Now(),
	})
}

func (r *Registrar) publish(ctx context.Context, topic string, msg proto.Message) error {
	payload, err := proto.Marshal(msg)
	if err != nil {
		return err
	}
	return r.pub.Publish(ctx, messaging.Event{Topic: topic, Publisher: r.instanceID, Payload: payload})
}

func normalize(tasks []string) []string {
	out := slices.DeleteFunc(slices.Clone(tasks), func(t string) bool { return t == "" })
	slices.Sort(out)
	return slices.Compact(out)
}
