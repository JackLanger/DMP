package discovery

import (
	"context"
	"slices"
	"testing"
	"time"

	discoveryv1 "cocaine/contracts/gen/discovery/v1"
	"cocaine/messaging"

	"google.golang.org/protobuf/proto"
)

type heartbeatRecorder struct {
	events []messaging.Event
}

func (p *heartbeatRecorder) Publish(_ context.Context, event messaging.Event) error {
	p.events = append(p.events, event)
	return nil
}

func TestEveryHeartbeatCarriesCompleteDescriptors(t *testing.T) {
	pub := &heartbeatRecorder{}
	a := Capability{Name: "example.a", View: View{Version: 1, Kind: "link", URL: "https://example.test/a"}}
	b := Capability{Name: "example.b", View: View{Version: 1, Kind: "link", URL: "https://example.test/b"}}
	r, err := NewRegistrar(pub, "example", nil, WithCapabilities(a, b))
	if err != nil {
		t.Fatal(err)
	}
	input := []Capability{b}
	for i := 0; i < 3; i++ {
		if i == 2 {
			r.SetCapabilities(input...)
			input[0] = a
		}
		if err := r.heartbeat(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	for i, event := range pub.events {
		var hb discoveryv1.ServiceHeartbeat
		if err := proto.Unmarshal(event.Payload, &hb); err != nil {
			t.Fatal(err)
		}
		want := []Capability{a, b}
		if i == 2 {
			want = []Capability{b}
		}
		got := make([]Capability, 0, len(hb.Capabilities))
		for _, c := range hb.Capabilities {
			got = append(got, Capability{Name: c.Name, View: View{Version: c.View.Version, Kind: c.View.Kind, URL: c.View.Url}})
		}
		if event.Topic != TopicHeartbeat || !slices.Equal(got, want) {
			t.Fatalf("heartbeat %d: got %+v, want %+v", i, got, want)
		}
	}
	if len(pub.events) != 3 {
		t.Fatalf("got %d heartbeats, want 3", len(pub.events))
	}
}

func TestCatalogueTracksPushedSnapshots(t *testing.T) {
	broker := messaging.NewBroker()
	defer broker.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	changes := make(chan Change, 10)
	reg := NewRegistry(WithOnChange(func(c Change) { changes <- c }))
	if err := reg.Watch(ctx, broker); err != nil {
		t.Fatal(err)
	}
	view := View{Version: 1, Kind: "link", URL: "https://example.test/ui"}
	a := Capability{Name: "example.a", View: view}
	b := Capability{Name: "example.b", View: view}
	c := Capability{Name: "other.c", View: view}
	first, err := NewRegistrar(broker, "example", nil, WithInstanceID("one"), WithInterval(time.Hour), WithCapabilities(a, b))
	if err != nil {
		t.Fatal(err)
	}
	second, err := NewRegistrar(broker, "other", nil, WithInstanceID("two"), WithCapabilities(c))
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- first.Run(ctx) }()
	defer func() { cancel(); <-done }()
	waitChange := func(kind ChangeKind) {
		t.Helper()
		select {
		case change := <-changes:
			if change.Kind != kind {
				t.Fatalf("change = %+v, want %v", change, kind)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("no discovery change")
		}
	}
	waitChange(Available)
	if err := second.heartbeat(ctx); err != nil {
		t.Fatal(err)
	}
	waitChange(Available)
	got := reg.Catalogue()
	if len(got) != 2 || got[0].ServiceID != "example" || !slices.Equal(got[0].Capabilities, []Capability{a, b}) ||
		got[1].ServiceID != "other" || !slices.Equal(got[1].Capabilities, []Capability{c}) {
		t.Fatalf("catalogue = %+v", got)
	}
	got[0].Capabilities[0].Name = "changed"
	if reg.Catalogue()[0].Capabilities[0] != a {
		t.Fatal("catalogue exposes internal state")
	}

	first.SetCapabilities(b)
	waitChange(Updated)
	if got = reg.Catalogue(); len(got) != 2 || !slices.Equal(got[0].Capabilities, []Capability{b}) || len(reg.ByCapability(a.Name)) != 0 {
		t.Fatalf("replacement not reflected: %+v", got)
	}
	first.SetCapabilities()
	waitChange(Updated)
	if got = reg.Catalogue(); len(got) != 1 || got[0].InstanceID != "two" {
		t.Fatalf("empty snapshot not reflected: %+v", got)
	}
	first.SetCapabilities(a, b)
	waitChange(Updated)
	if err := second.unregister(); err != nil {
		t.Fatal(err)
	}
	waitChange(Removed)
	if got = reg.Catalogue(); len(got) != 1 || !slices.Equal(got[0].Capabilities, []Capability{a, b}) {
		t.Fatalf("unregistration not reflected: %+v", got)
	}
}

func TestCatalogueExpiresAndRecovers(t *testing.T) {
	reg := NewRegistry(WithRetention(time.Hour))
	now := time.Now()
	reg.now = func() time.Time { return now }
	hb := &discoveryv1.ServiceHeartbeat{
		ServiceId: "example", InstanceId: "one", IntervalSeconds: 1,
		Capabilities: []*discoveryv1.Capability{{Name: "example.a"}},
	}
	reg.heartbeat(hb)
	if len(reg.Catalogue()) != 1 {
		t.Fatal("heartbeat missing from catalogue")
	}
	now = now.Add(4 * time.Second)
	if len(reg.Catalogue()) != 0 || len(reg.Instances()) != 1 {
		t.Fatal("unavailable provider should remain known but not be offered")
	}
	reg.heartbeat(hb)
	if len(reg.Catalogue()) != 1 {
		t.Fatal("recovered provider missing from catalogue")
	}
}

func TestCapabilitiesEnumeratesDistinctAvailableDescriptors(t *testing.T) {
	reg := NewRegistry(WithRetention(time.Hour))
	now := time.Now()
	reg.now = func() time.Time { return now }
	a := &discoveryv1.Capability{Name: "example.a", View: &discoveryv1.View{Version: 1, Kind: "link", Url: "https://example.test/a"}}
	alternative := &discoveryv1.Capability{Name: "example.a", View: &discoveryv1.View{Version: 1, Kind: "link", Url: "https://example.test/other"}}
	b := &discoveryv1.Capability{Name: "example.b"}
	first := &discoveryv1.ServiceHeartbeat{ServiceId: "example", InstanceId: "one", IntervalSeconds: 1, Capabilities: []*discoveryv1.Capability{a, b}}
	second := &discoveryv1.ServiceHeartbeat{ServiceId: "example", InstanceId: "two", IntervalSeconds: 10, Capabilities: []*discoveryv1.Capability{a, alternative}}
	reg.heartbeat(first)
	reg.heartbeat(second)

	want := []Capability{
		{Name: "example.a", View: View{Version: 1, Kind: "link", URL: "https://example.test/a"}},
		{Name: "example.b"},
		{Name: "example.a", View: View{Version: 1, Kind: "link", URL: "https://example.test/other"}},
	}
	got := reg.Capabilities()
	if !slices.Equal(got, want) {
		t.Fatalf("capabilities = %+v, want %+v", got, want)
	}
	got[0].Name = "changed"
	if !slices.Equal(reg.Capabilities(), want) {
		t.Fatal("returned descriptors expose registry state")
	}

	now = now.Add(4 * time.Second)
	if got = reg.Capabilities(); !slices.Equal(got, []Capability{want[0], want[2]}) {
		t.Fatalf("capabilities after expiry = %+v", got)
	}
	second.Capabilities = nil
	reg.heartbeat(second)
	if got = reg.Capabilities(); len(got) != 0 {
		t.Fatalf("capabilities after empty snapshot = %+v", got)
	}
	reg.heartbeat(first)
	if got = reg.Capabilities(); !slices.Equal(got, want[:2]) {
		t.Fatalf("capabilities after recovery = %+v", got)
	}
	reg.remove(first.InstanceId)
	if got = reg.Capabilities(); len(got) != 0 {
		t.Fatalf("capabilities after removal = %+v", got)
	}
}
