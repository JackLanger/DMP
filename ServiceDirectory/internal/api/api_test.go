package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"cocaine/discovery"
)

type fake []discovery.Instance

func (f fake) Instances() []discovery.Instance { return f }

func get(t *testing.T, l Lister, method string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	New(l).ServeHTTP(rec, httptest.NewRequest(method, "/v1/services", nil))
	return rec
}

func TestListsAvailableServicesWithUIURL(t *testing.T) {
	rec := get(t, fake{
		{ServiceID: "llm", InstanceID: "llm-1", Tasks: []string{"text.generate"}, Available: true},
		{ServiceID: "llm", InstanceID: "llm-2", Tasks: []string{"text.generate", "text.summarize"}, UIURL: "https://llm.example/ui", Available: true},
		{ServiceID: "down", InstanceID: "down-1", Tasks: []string{"x"}, UIURL: "https://down.example", Available: false},
		{ServiceID: "wiki", InstanceID: "wiki-1", Available: true},
	}, http.MethodGet)

	if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("code=%d headers=%v", rec.Code, rec.Header())
	}
	var got []Service
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	want := []Service{
		{ServiceID: "llm", Tasks: []string{"text.generate", "text.summarize"}, UIURL: "https://llm.example/ui", Instances: 2},
		{ServiceID: "wiki", Tasks: []string{}, Instances: 1},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestEmptyListIsJSONArrayAndOnlyGetAllowed(t *testing.T) {
	if body := get(t, fake{}, http.MethodGet).Body.String(); body != "[]\n" {
		t.Fatalf("body = %q", body)
	}
	if code := get(t, fake{}, http.MethodPost).Code; code != http.StatusMethodNotAllowed {
		t.Fatalf("code = %d", code)
	}
}
