package main

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"cocaine/discovery"
	"cocaine/kafka"
)

func handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /ui", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<!doctype html><html lang="en"><title>Greeting</title>
<h1>Greeting capability</h1><button id="greet">Get greeting</button><p id="result"></p>
<script>document.getElementById('greet').onclick = async () => {
  const response = await fetch('api/greeting');
  document.getElementById('result').textContent = (await response.json()).message;
}</script></html>`))
	})
	mux.HandleFunc("GET /api/greeting", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"message": "Hello from the greeting service"})
	})
	return mux
}

func run(ctx context.Context) error {
	brokers := os.Getenv("COCAINE_KAFKA_BROKERS")
	publicURL, err := url.Parse(os.Getenv("GREETING_PUBLIC_URL"))
	if brokers == "" || err != nil || publicURL == nil || (publicURL.Scheme != "http" && publicURL.Scheme != "https") ||
		publicURL.Hostname() == "" || publicURL.User != nil || publicURL.RawQuery != "" || publicURL.Fragment != "" {
		return errors.New("COCAINE_KAFKA_BROKERS and an absolute HTTP(S) GREETING_PUBLIC_URL without credentials, query or fragment are required")
	}
	transport, err := kafka.New(strings.Split(brokers, ","), "greeting",
		kafka.WithErrorHandler(func(err error) { log.Printf("cocaine: %v", err) }))
	if err != nil {
		return err
	}
	defer transport.Close()
	viewURL := strings.TrimRight(publicURL.String(), "/") + "/ui"
	registrar, err := discovery.NewRegistrar(transport, "greeting", nil,
		discovery.WithEndpoint(publicURL.String()),
		discovery.WithCapabilities(discovery.Capability{
			Name: "example.greeting",
			View: discovery.View{Version: 1, Kind: "link", URL: viewURL},
		}))
	if err != nil {
		return err
	}
	address := os.Getenv("GREETING_LISTEN_ADDRESS")
	if address == "" {
		address = "127.0.0.1:8091"
	}
	server := &http.Server{Addr: address, Handler: handler(), ReadHeaderTimeout: 5 * time.Second}
	errs := make(chan error, 1)
	go func() { errs <- server.ListenAndServe() }()
	discoveryCtx, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- registrar.Run(discoveryCtx) }()
	select {
	case err = <-errs:
		if errors.Is(err, http.ErrServerClosed) {
			err = nil
		}
	case <-ctx.Done():
		shutdown, stop := context.WithTimeout(context.Background(), 5*time.Second)
		err = server.Shutdown(shutdown)
		stop()
	}
	cancel()
	if unregisterErr := <-done; err == nil {
		err = unregisterErr
	}
	return err
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx); err != nil {
		log.Fatal(err)
	}
}
