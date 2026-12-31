package main

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/baldaworks/balda/gateway/bridge"
	"github.com/baldaworks/balda/gateway/server"
	"github.com/rs/zerolog"
)

func main() {
	log := zerolog.New(os.Stderr).With().Timestamp().Logger()
	if err := run(log); err != nil {
		log.Error().Err(err).Msg("gateway stopped")
		os.Exit(1)
	}
}
func run(log zerolog.Logger) error {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	link, err := bridge.ConnectGateway(os.Getenv("BALDA_GATEWAY_NATS_URL"), os.Getenv("BALDA_GATEWAY_KEY_FILE"), os.Getenv("BALDA_GATEWAY_NATS_CREDS"))
	if err != nil {
		return err
	}
	defer link.Close()
	handler, err := server.New(link, os.Getenv("BALDA_HTTP_BASE_PATH"), log)
	if err != nil {
		return err
	}
	addr := os.Getenv("BALDA_GATEWAY_LISTEN_ADDR")
	if addr == "" {
		addr = "127.0.0.1:8098"
	}
	srv := http.Server{Addr: addr, Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 15 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 32 << 10}
	done := make(chan error, 1)
	go func() { done <- srv.ListenAndServe() }()
	select {
	case <-ctx.Done():
		shutdown, stop := context.WithTimeout(context.Background(), 15*time.Second)
		defer stop()
		return srv.Shutdown(shutdown)
	case err := <-done:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
}
