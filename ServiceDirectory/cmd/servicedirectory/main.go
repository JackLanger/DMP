package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"cocaine/discovery"
	"cocaine/kafka"
	core "go-core"

	"github.com/JackLanger/DMP/ServiceDirectory/internal/api"
)

const consumerGroup = "service-directory"

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	if err := core.LoadEnvironmentFile(".env"); err != nil {
		return err
	}
	brokers := os.Getenv("DIRECTORY_KAFKA_BROKERS")
	if brokers == "" {
		return errors.New("DIRECTORY_KAFKA_BROKERS is required")
	}
	address := os.Getenv("DIRECTORY_LISTEN_ADDRESS")
	if address == "" {
		address = "127.0.0.1:8090"
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	transport, err := kafka.New(strings.Split(brokers, ","), consumerGroup,
		kafka.WithStartAtLatest(),
		kafka.WithErrorHandler(func(err error) { log.Printf("cocaine: %v", err) }))
	if err != nil {
		return err
	}
	defer transport.Close()

	registry := discovery.NewRegistry(discovery.WithOnChange(func(c discovery.Change) {
		log.Printf("service %s/%s changed: %d", c.Instance.ServiceID, c.Instance.InstanceID, c.Kind)
	}))
	if err := registry.Watch(ctx, transport); err != nil {
		return err
	}

	server := &http.Server{
		Addr:              address,
		Handler:           api.New(registry),
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	errs := make(chan error, 1)
	go func() { errs <- server.ListenAndServe() }()
	select {
	case err := <-errs:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	case <-ctx.Done():
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return server.Shutdown(shutdown)
	}
	return nil
}
