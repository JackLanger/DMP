package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestGreetingUIAndAPI(t *testing.T) {
	for _, test := range []struct {
		path, contentType, content string
	}{
		{"/ui", "text/html", "api/greeting"},
		{"/api/greeting", "application/json", "Hello from the greeting service"},
	} {
		rec := httptest.NewRecorder()
		handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, test.path, nil))
		if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Header().Get("Content-Type"), test.contentType) || !strings.Contains(rec.Body.String(), test.content) {
			t.Fatalf("%s: code=%d headers=%v body=%q", test.path, rec.Code, rec.Header(), rec.Body.String())
		}
	}
}
