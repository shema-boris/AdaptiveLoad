// Package server runs an HTTP server with a bounded graceful shutdown.
package server

import (
	"context"
	"errors"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
)

func Run(addr string, handler http.Handler) error {
	signals, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return RunContext(signals, addr, handler)
}

// RunContext stops accepting new requests on cancellation and drains active ones.
func RunContext(ctx context.Context, addr string, handler http.Handler) error {

	requests, cancel := context.WithCancel(context.Background())
	defer cancel()
	srv := &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
		BaseContext:       func(net.Listener) context.Context { return requests },
	}
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	log.Printf("listening on %s", listener.Addr())
	return serve(ctx, srv, listener, cancel)
}

func serve(ctx context.Context, srv *http.Server, listener net.Listener, cancel context.CancelFunc) error {
	done := make(chan error, 1)
	go func() { done <- srv.Serve(listener) }()

	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		log.Print("shutting down")
	}
	deadline, release := context.WithTimeout(context.Background(), 15*time.Second)
	defer release()
	if err := srv.Shutdown(deadline); err != nil {
		cancel()
		return errors.Join(err, srv.Close())
	}
	if err := <-done; !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
