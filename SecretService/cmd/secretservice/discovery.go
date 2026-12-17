package main

import (
	"context"
	"log"
	"os"
	"strings"

	"cocaine/discovery"
	"cocaine/kafka"
)

const serviceID = "secret-service"

// startDiscovery announces this instance on Cocaine when COCAINE_KAFKA_BROKERS
// is set. Discovery is optional: without brokers the service runs standalone.
// The returned function stops heartbeating, publishes the unregistration and
// closes the transport.
func startDiscovery(ctx context.Context) (func(), error) {
	raw := os.Getenv("COCAINE_KAFKA_BROKERS")
	if raw == "" {
		return func() {}, nil
	}
	transport, err := kafka.New(strings.Split(raw, ","), serviceID,
		kafka.WithErrorHandler(func(err error) { log.Printf("cocaine: %v", err) }))
	if err != nil {
		return nil, err
	}
	var opts []discovery.RegistrarOption
	if endpoint := os.Getenv("COCAINE_ADVERTISE_URL"); endpoint != "" {
		opts = append(opts, discovery.WithEndpoint(endpoint))
	}
	registrar, err := discovery.NewRegistrar(transport, serviceID, []string{
		"auth.login",
		"auth.refresh",
		"auth.introspect",
		"file.gateway",
	}, opts...)
	if err != nil {
		_ = transport.Close()
		return nil, err
	}
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := registrar.Run(runCtx); err != nil {
			log.Printf("cocaine: unregister failed: %v", err)
		}
	}()
	return func() {
		cancel()
		<-done
		if err := transport.Close(); err != nil {
			log.Printf("cocaine: close failed: %v", err)
		}
	}, nil
}
