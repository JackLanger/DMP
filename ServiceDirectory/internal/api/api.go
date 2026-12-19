package api

import (
	"encoding/json"
	"net/http"
	"slices"

	"cocaine/discovery"
)

// Lister is the part of discovery.Registry the API needs.
type Lister interface {
	Instances() []discovery.Instance
}

// Service is one logical service that currently has at least one available instance.
type Service struct {
	ServiceID    string                 `json:"serviceId"`
	Tasks        []string               `json:"tasks"`
	UIURL        string                 `json:"uiUrl,omitempty"`
	Capabilities []discovery.Capability `json:"capabilities,omitempty"`
	Instances    int                    `json:"instances"`
}

// New serves GET /v1/services. It performs no authentication: run it only
// behind the ingress/gateway that authenticates Portal users.
func New(l Lister) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/services", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(group(l.Instances()))
	})
	return mux
}

// group merges available instances per service. Instances arrive ordered by
// service and instance id, so the chosen UI URL is deterministic.
func group(instances []discovery.Instance) []Service {
	out := []Service{}
	for _, i := range instances {
		if !i.Available {
			continue
		}
		if n := len(out); n == 0 || out[n-1].ServiceID != i.ServiceID {
			out = append(out, Service{ServiceID: i.ServiceID, Tasks: []string{}})
		}
		s := &out[len(out)-1]
		s.Instances++
		if s.UIURL == "" {
			s.UIURL = i.UIURL
		}
		s.Tasks = append(s.Tasks, i.Tasks...)
		for _, c := range i.Capabilities {
			if !slices.Contains(s.Capabilities, c) {
				s.Capabilities = append(s.Capabilities, c)
			}
		}
	}
	for i := range out {
		slices.Sort(out[i].Tasks)
		out[i].Tasks = slices.Compact(out[i].Tasks)
	}
	return out
}
