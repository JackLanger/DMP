package discovery

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"cocaine/messaging"

	discoveryv1 "cocaine/contracts/gen/discovery/v1"

	"google.golang.org/protobuf/proto"
)

const (
	// A missed heartbeat only marks an instance unavailable; a later one restores it.
	missedHeartbeats = 3
	defaultRetention = 10 * time.Minute
	defaultSweep     = time.Second
)

// Instance is the consumer-side view of one service instance.
type Instance struct {
	ServiceID    string
	InstanceID   string
	Tasks        []string
	Capabilities []Capability
	UIURL        string // empty when the service exposes no (valid) UI
	Endpoint     string // empty when the instance advertises no (valid) endpoint
	LastSeen     time.Time
	Available    bool
}

// ChangeKind describes a lifecycle transition of an instance.
type ChangeKind int

const (
	// Available: first heartbeat, or recovery after being unavailable.
	Available ChangeKind = iota + 1
	// Updated: advertised metadata changed while available.
	Updated
	// Unavailable: heartbeats stopped; the instance may still come back.
	Unavailable
	// Removed: unregistered gracefully or expired.
	Removed
)

// Change is delivered to the OnChange callback, in order, one at a time.
type Change struct {
	Kind     ChangeKind
	Instance Instance
}

// RegistryOption configures a Registry.
type RegistryOption func(*Registry)

// WithRetention sets how long unavailable instances are kept before removal.
func WithRetention(d time.Duration) RegistryOption {
	return func(r *Registry) {
		if d > 0 {
			r.retention = d
		}
	}
}

// WithSweepInterval sets how often Watch checks for missed heartbeats.
func WithSweepInterval(d time.Duration) RegistryOption {
	return func(r *Registry) {
		if d > 0 {
			r.sweepEvery = d
		}
	}
}

// WithOnChange registers a callback for instance lifecycle changes, which lets
// a service load or unload a plugin as it appears or disappears. Callbacks run
// serialized and in order; they must be quick and must not block.
func WithOnChange(fn func(Change)) RegistryOption {
	return func(r *Registry) { r.onChange = fn }
}

// Registry automatically maintains a local catalogue from pushed heartbeats.
// Each registry is an eventually consistent projection, not an authority.
type Registry struct {
	retention  time.Duration
	sweepEvery time.Duration
	onChange   func(Change)
	now        func() time.Time

	dmu       sync.Mutex // serializes callbacks and preserves their order
	mu        sync.Mutex
	instances map[string]*entry
	next      uint64 // round-robin cursor for Resolve
}

type entry struct {
	serviceID    string
	instanceID   string
	tasks        []string
	capabilities []Capability
	uiURL        string
	endpoint     string
	lastSeen     time.Time
	timeout      time.Duration
	available    bool
}

func (e *entry) view(now time.Time) Instance {
	return Instance{
		ServiceID:    e.serviceID,
		InstanceID:   e.instanceID,
		Tasks:        slices.Clone(e.tasks),
		Capabilities: slices.Clone(e.capabilities),
		UIURL:        e.uiURL,
		Endpoint:     e.endpoint,
		LastSeen:     e.lastSeen,
		Available:    e.available && now.Sub(e.lastSeen) <= e.timeout,
	}
}

func NewRegistry(opts ...RegistryOption) *Registry {
	r := &Registry{
		retention:  defaultRetention,
		sweepEvery: defaultSweep,
		now:        time.Now,
		instances:  map[string]*entry{},
	}
	for _, opt := range opts {
		opt(r)
	}
	return r
}

// Watch subscribes to discovery events and starts the timeout sweeper. Both
// stop when ctx ends.
func (r *Registry) Watch(ctx context.Context, sub messaging.Subscriber) error {
	if err := sub.Subscribe(ctx, []string{TopicHeartbeat, TopicUnregistered}, r.handle); err != nil {
		return err
	}
	go func() {
		ticker := time.NewTicker(r.sweepEvery)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				r.sweep()
			}
		}
	}()
	return nil
}

func (r *Registry) handle(_ context.Context, ev messaging.Event) error {
	switch ev.Topic {
	case TopicHeartbeat:
		var hb discoveryv1.ServiceHeartbeat
		if err := proto.Unmarshal(ev.Payload, &hb); err != nil {
			return fmt.Errorf("discovery: bad heartbeat: %w", err)
		}
		if hb.InstanceId == "" {
			return errors.New("discovery: heartbeat without instance id")
		}
		r.heartbeat(&hb)
	case TopicUnregistered:
		var u discoveryv1.ServiceUnregistered
		if err := proto.Unmarshal(ev.Payload, &u); err != nil {
			return fmt.Errorf("discovery: bad unregistration: %w", err)
		}
		r.remove(u.InstanceId)
	}
	return nil
}

func (r *Registry) heartbeat(hb *discoveryv1.ServiceHeartbeat) {
	interval := time.Duration(hb.IntervalSeconds) * time.Second
	if interval == 0 {
		interval = DefaultInterval
	}
	now := r.now()
	capabilities := make([]Capability, 0, len(hb.Capabilities))
	for _, c := range hb.Capabilities {
		if c == nil || c.Name == "" {
			continue
		}
		v := c.GetView()
		capabilities = append(capabilities, Capability{Name: c.Name, View: View{
			Version: v.GetVersion(), Kind: v.GetKind(), URL: v.GetUrl(),
		}})
	}
	next := &entry{
		serviceID:    hb.ServiceId,
		instanceID:   hb.InstanceId,
		tasks:        normalize(hb.AvailableTasks),
		capabilities: capabilities,
		uiURL:        validUIURL(hb.UiUrl),
		endpoint:     validEndpoint(hb.Endpoint),
		lastSeen:     now,
		timeout:      missedHeartbeats * interval,
		available:    true,
	}

	r.mu.Lock()
	old, known := r.instances[hb.InstanceId]
	r.instances[hb.InstanceId] = next
	var changes []Change
	switch {
	case !known || !old.view(now).Available:
		changes = append(changes, Change{Available, next.view(now)})
	case !slices.Equal(old.tasks, next.tasks) || !slices.Equal(old.capabilities, next.capabilities) || old.uiURL != next.uiURL || old.endpoint != next.endpoint || old.serviceID != next.serviceID:
		changes = append(changes, Change{Updated, next.view(now)})
	}
	r.commit(changes)
}

func (r *Registry) remove(instanceID string) {
	now := r.now()
	r.mu.Lock()
	var changes []Change
	if e, ok := r.instances[instanceID]; ok {
		delete(r.instances, instanceID)
		v := e.view(now)
		v.Available = false
		changes = append(changes, Change{Removed, v})
	}
	r.commit(changes)
}

// sweep marks instances with missed heartbeats unavailable and drops expired ones.
func (r *Registry) sweep() {
	now := r.now()
	r.mu.Lock()
	var changes []Change
	for id, e := range r.instances {
		if e.available && now.Sub(e.lastSeen) > e.timeout {
			e.available = false
			changes = append(changes, Change{Unavailable, e.view(now)})
		}
		if now.Sub(e.lastSeen) > r.retention {
			delete(r.instances, id)
			changes = append(changes, Change{Removed, e.view(now)})
		}
	}
	slices.SortStableFunc(changes, func(a, b Change) int {
		return strings.Compare(a.Instance.InstanceID, b.Instance.InstanceID)
	})
	r.commit(changes)
}

// commit must be called with r.mu held. It releases r.mu, then delivers the
// changes while holding dmu, acquired before r.mu is released so deliveries
// keep the order in which state changed.
func (r *Registry) commit(changes []Change) {
	if len(changes) == 0 || r.onChange == nil {
		r.mu.Unlock()
		return
	}
	r.dmu.Lock()
	r.mu.Unlock()
	defer r.dmu.Unlock()
	for _, c := range changes {
		r.deliver(c)
	}
}

func (r *Registry) deliver(c Change) {
	defer func() { _ = recover() }() // a faulty callback must not kill discovery
	r.onChange(c)
}

// Instances returns all known instances, including unavailable ones, ordered by
// service and instance id.
func (r *Registry) Instances() []Instance {
	r.sweep()
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.now()
	out := make([]Instance, 0, len(r.instances))
	for _, e := range r.instances {
		out = append(out, e.view(now))
	}
	slices.SortFunc(out, func(a, b Instance) int {
		return strings.Compare(a.ServiceID+"/"+a.InstanceID, b.ServiceID+"/"+b.InstanceID)
	})
	return out
}

// Capabilities enumerates distinct descriptors advertised by available
// instances, in instance order and then heartbeat order. Descriptors with
// the same name but different views are distinct. It does not initiate discovery.
func (r *Registry) Capabilities() []Capability {
	out := []Capability{}
	seen := make(map[Capability]struct{})
	for _, instance := range r.Instances() {
		if !instance.Available {
			continue
		}
		for _, capability := range instance.Capabilities {
			if _, ok := seen[capability]; !ok {
				seen[capability] = struct{}{}
				out = append(out, capability)
			}
		}
	}
	return out
}

// Catalogue returns available instances advertising capabilities, with their
// complete descriptors and service metadata, ordered as in Instances.
func (r *Registry) Catalogue() []Instance {
	return slices.DeleteFunc(r.Instances(), func(i Instance) bool {
		return !i.Available || len(i.Capabilities) == 0
	})
}

// ByTask returns available instances currently offering task.
func (r *Registry) ByTask(task string) []Instance {
	all := r.Instances()
	return slices.DeleteFunc(all, func(i Instance) bool {
		return !i.Available || !slices.Contains(i.Tasks, task)
	})
}

// ByCapability optionally filters available instances by capability name.
func (r *Registry) ByCapability(name string) []Instance {
	all := r.Instances()
	return slices.DeleteFunc(all, func(i Instance) bool {
		return !i.Available || !slices.ContainsFunc(i.Capabilities, func(c Capability) bool { return c.Name == name })
	})
}

// ErrNoInstance is returned by Resolve when no available instance offers the
// task at a known endpoint.
var ErrNoInstance = errors.New("discovery: no available instance for task")

// Resolve picks an available instance that offers task and advertises an
// endpoint, rotating round-robin across calls so load spreads over instances.
// It returns ErrNoInstance when there is none; callers should retry later,
// since instances appear and recover at runtime.
func (r *Registry) Resolve(task string) (Instance, error) {
	candidates := slices.DeleteFunc(r.ByTask(task), func(i Instance) bool { return i.Endpoint == "" })
	if len(candidates) == 0 {
		return Instance{}, fmt.Errorf("%w %q", ErrNoInstance, task)
	}
	r.mu.Lock()
	i := r.next % uint64(len(candidates))
	r.next++
	r.mu.Unlock()
	return candidates[i], nil
}

// validEndpoint returns raw only if it is an absolute URL with a scheme and
// host and no embedded credentials, which would otherwise leak through logs.
func validEndpoint(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Hostname() == "" || u.User != nil {
		return ""
	}
	return raw
}

// validUIURL returns raw only if it is an absolute http(s) URL, since it will
// end up in browsers; anything else (javascript:, data:, relative) is dropped.
func validUIURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return ""
	}
	return raw
}
