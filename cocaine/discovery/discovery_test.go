package discovery

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	discoveryv1 "cocaine/contracts/gen/discovery/v1"
	"cocaine/messaging"

	"google.golang.org/protobuf/proto"
)

func eventually(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("condition not met in time")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func tasksOf(r *Registry, id string) []string {
	for _, i := range r.Instances() {
		if i.InstanceID == id {
			return i.Tasks
		}
	}
	return nil
}

func TestRuntimeRegistrationLifecycle(t *testing.T) {
	broker := messaging.NewBroker()
	defer broker.Close()

	reg := NewRegistry()
	if err := reg.Watch(context.Background(), broker); err != nil {
		t.Fatal(err)
	}

	r, err := NewRegistrar(broker, "llm", []string{"text.generate"}, WithInstanceID("llm-1"))
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- r.Run(ctx) }()

	// a service appears at runtime without any registration handshake
	eventually(t, func() bool { return len(reg.ByTask("text.generate")) == 1 })

	// capabilities change at runtime and are visible without waiting for the interval
	r.SetTasks("text.summarize", "text.summarize", "")
	eventually(t, func() bool { return slices.Equal(tasksOf(reg, "llm-1"), []string{"text.summarize"}) })
	if got := reg.ByTask("text.generate"); len(got) != 0 {
		t.Fatalf("stale task still offered: %+v", got)
	}

	// graceful shutdown removes the instance
	stop()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	eventually(t, func() bool { return len(reg.Instances()) == 0 })
}

func TestMissedHeartbeatsMarkUnavailableThenRecover(t *testing.T) {
	broker := messaging.NewBroker()
	defer broker.Close()

	now := time.Now()
	reg := NewRegistry(WithRetention(time.Hour), WithSweepInterval(time.Hour))
	reg.now = func() time.Time { return now }
	if err := reg.Watch(context.Background(), broker); err != nil {
		t.Fatal(err)
	}
	r, _ := NewRegistrar(broker, "idx", []string{"document.index"}, WithInstanceID("idx-1"))
	_ = r.heartbeat(context.Background())
	eventually(t, func() bool { return len(reg.ByTask("document.index")) == 1 })

	now = now.Add(16 * time.Second) // beyond 3 missed 5s intervals
	if got := reg.Instances(); len(got) != 1 || got[0].Available {
		t.Fatalf("want one unavailable instance, got %+v", got)
	}
	if got := reg.ByTask("document.index"); len(got) != 0 {
		t.Fatalf("unavailable instance offered: %+v", got)
	}

	_ = r.heartbeat(context.Background())
	eventually(t, func() bool { return len(reg.ByTask("document.index")) == 1 })

	now = now.Add(2 * time.Hour) // past retention: dropped entirely
	if got := reg.Instances(); len(got) != 0 {
		t.Fatalf("want pruned, got %+v", got)
	}
}

func TestRegistryReportsMalformedPayload(t *testing.T) {
	errs := make(chan error, 1)
	broker := messaging.NewBroker(messaging.WithErrorHandler(func(_ messaging.Event, err error) { errs <- err }))
	defer broker.Close()
	reg := NewRegistry()
	_ = reg.Watch(context.Background(), broker)

	_ = broker.Publish(context.Background(), messaging.Event{Topic: TopicHeartbeat, Payload: []byte{0xff, 0xff}})
	select {
	case <-errs:
	case <-time.After(2 * time.Second):
		t.Fatal("malformed payload not reported")
	}
}

func TestUIURLIsPropagatedAndValidated(t *testing.T) {
	broker := messaging.NewBroker()
	defer broker.Close()
	reg := NewRegistry()
	_ = reg.Watch(context.Background(), broker)

	if _, err := NewRegistrar(broker, "bad", nil, WithUIURL("javascript:alert(1)")); err == nil {
		t.Fatal("registrar accepted non-http ui url")
	}
	good, _ := NewRegistrar(broker, "wiki", nil, WithInstanceID("wiki-1"), WithUIURL("https://wiki.example/ui"))
	_ = good.heartbeat(context.Background())

	// a peer on another stack that ignores the registrar's validation
	payload, _ := proto.Marshal(&discoveryv1.ServiceHeartbeat{ServiceId: "evil", InstanceId: "evil-1", UiUrl: "javascript:alert(1)"})
	_ = broker.Publish(context.Background(), messaging.Event{Topic: TopicHeartbeat, Payload: payload})

	eventually(t, func() bool { return len(reg.Instances()) == 2 })
	for _, i := range reg.Instances() {
		switch i.InstanceID {
		case "wiki-1":
			if i.UIURL != "https://wiki.example/ui" {
				t.Fatalf("ui url = %q", i.UIURL)
			}
		case "evil-1":
			if i.UIURL != "" {
				t.Fatalf("unsafe ui url kept: %q", i.UIURL)
			}
		}
	}
}

func TestCapabilityDiscoveryAndUpdates(t *testing.T) {
	broker := messaging.NewBroker()
	defer broker.Close()
	changes := make(chan Change, 3)
	reg := NewRegistry(WithOnChange(func(c Change) { changes <- c }))
	if err := reg.Watch(context.Background(), broker); err != nil {
		t.Fatal(err)
	}
	view := View{Version: 1, Kind: "link", URL: "https://example.test/ui"}
	caps := []Capability{{Name: "example.one", View: view}, {Name: "example.two", View: view}}
	registrar, err := NewRegistrar(broker, "example", nil, WithInstanceID("example-1"), WithCapabilities(caps...))
	if err != nil {
		t.Fatal(err)
	}
	caps[0].Name = "mutated"
	if err := registrar.heartbeat(context.Background()); err != nil {
		t.Fatal(err)
	}
	eventually(t, func() bool { return len(reg.ByCapability("example.one")) == 1 })
	got := reg.ByCapability("example.one")
	if got[0].Capabilities[0].View != view || len(got[0].Capabilities) != 2 {
		t.Fatalf("missing metadata: %+v", got)
	}
	got[0].Capabilities[0].Name = "mutated"
	if len(reg.ByCapability("example.one")) != 1 {
		t.Fatal("returned capabilities alias registry state")
	}
	<-changes
	hb := &discoveryv1.ServiceHeartbeat{ServiceId: "example", InstanceId: "example-1",
		Capabilities: []*discoveryv1.Capability{{Name: "example.one", View: &discoveryv1.View{Version: 2, Kind: "future", Url: "opaque"}}}}
	payload, _ := proto.Marshal(hb)
	if err := broker.Publish(context.Background(), messaging.Event{Topic: TopicHeartbeat, Payload: payload}); err != nil {
		t.Fatal(err)
	}
	select {
	case change := <-changes:
		if change.Kind != Updated || change.Instance.Capabilities[0].View.Version != 2 {
			t.Fatalf("unexpected update: %+v", change)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("metadata update not reported")
	}
}

func TestLifecycleCallbacks(t *testing.T) {
	broker := messaging.NewBroker()
	defer broker.Close()

	var mu sync.Mutex
	var kinds []ChangeKind
	now := time.Now()
	reg := NewRegistry(WithSweepInterval(time.Hour), WithOnChange(func(c Change) {
		mu.Lock()
		kinds = append(kinds, c.Kind)
		mu.Unlock()
	}))
	reg.now = func() time.Time { mu.Lock(); defer mu.Unlock(); return now }
	if err := reg.Watch(context.Background(), broker); err != nil {
		t.Fatal(err)
	}
	got := func() []ChangeKind { mu.Lock(); defer mu.Unlock(); return slices.Clone(kinds) }
	want := func(w ...ChangeKind) {
		t.Helper()
		eventually(t, func() bool { return slices.Equal(got(), w) })
	}

	r, _ := NewRegistrar(broker, "ocr", []string{"ocr.run"}, WithInstanceID("ocr-1"))
	ctx := context.Background()

	_ = r.heartbeat(ctx)
	want(Available)
	_ = r.heartbeat(ctx) // unchanged heartbeat is not a change
	r.SetTasks("ocr.run", "ocr.batch")
	_ = r.heartbeat(ctx)
	want(Available, Updated)

	mu.Lock()
	now = now.Add(16 * time.Second)
	mu.Unlock()
	reg.sweep()
	want(Available, Updated, Unavailable)

	_ = r.heartbeat(ctx) // plugin comes back
	want(Available, Updated, Unavailable, Available)

	_ = r.unregister()
	want(Available, Updated, Unavailable, Available, Removed)
}

func TestResolveReturnsEndpointsRoundRobin(t *testing.T) {
	broker := messaging.NewBroker()
	defer broker.Close()
	reg := NewRegistry()
	_ = reg.Watch(context.Background(), broker)

	if _, err := NewRegistrar(broker, "bad", nil, WithEndpoint("llm.internal:9090")); err == nil {
		t.Fatal("registrar accepted endpoint without scheme")
	}
	if _, err := NewRegistrar(broker, "bad", nil, WithEndpoint("https://user:pw@llm.internal")); err == nil {
		t.Fatal("registrar accepted endpoint with credentials")
	}
	if _, err := reg.Resolve("text.generate"); !errors.Is(err, ErrNoInstance) {
		t.Fatalf("err = %v, want ErrNoInstance", err)
	}

	for _, id := range []string{"llm-1", "llm-2"} {
		r, _ := NewRegistrar(broker, "llm", []string{"text.generate"}, WithInstanceID(id), WithEndpoint("grpc://"+id+".internal:9090"))
		_ = r.heartbeat(context.Background())
	}
	// no endpoint advertised: never returned by Resolve
	noEP, _ := NewRegistrar(broker, "llm", []string{"text.generate"}, WithInstanceID("llm-3"))
	_ = noEP.heartbeat(context.Background())
	// a peer that skips the registrar's validation
	payload, _ := proto.Marshal(&discoveryv1.ServiceHeartbeat{ServiceId: "llm", InstanceId: "llm-4",
		AvailableTasks: []string{"text.generate"}, Endpoint: "://broken"})
	_ = broker.Publish(context.Background(), messaging.Event{Topic: TopicHeartbeat, Payload: payload})
	eventually(t, func() bool { return len(reg.Instances()) == 4 })

	seen := map[string]int{}
	for range 4 {
		i, err := reg.Resolve("text.generate")
		if err != nil || i.Endpoint == "" {
			t.Fatalf("resolve = %+v, %v", i, err)
		}
		seen[i.InstanceID]++
	}
	if len(seen) != 2 || seen["llm-1"] != 2 || seen["llm-2"] != 2 {
		t.Fatalf("not round-robin over endpoint instances: %v", seen)
	}
}
