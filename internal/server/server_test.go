package server

import (
	"context"
	"io"
	"net"
	"net/http"
	"testing"
	"time"
)

func TestCancellationDrainsActiveRequest(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	requests, cancelRequests := context.WithCancel(context.Background())
	defer cancelRequests()
	started := make(chan struct{})
	draining := make(chan struct{})
	srv := &http.Server{
		BaseContext: func(net.Listener) context.Context { return requests },
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			close(started)
			select {
			case <-draining:
				if r.Context().Err() != nil {
					t.Error("request canceled during graceful shutdown")
				}
				w.WriteHeader(http.StatusNoContent)
			case <-r.Context().Done():
				t.Error("request canceled before graceful shutdown")
			}
		}),
	}
	srv.RegisterOnShutdown(func() { close(draining) })
	done := make(chan error, 1)
	go func() { done <- serve(ctx, srv, listener, cancelRequests) }()
	response := make(chan int, 1)
	go func() {
		client := &http.Client{Timeout: 5 * time.Second}
		resp, err := client.Get("http://" + listener.Addr().String())
		if err != nil {
			t.Error(err)
			response <- 0
			return
		}
		defer resp.Body.Close()
		io.Copy(io.Discard, resp.Body)
		response <- resp.StatusCode
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("request did not start")
	}
	cancel()
	if status := <-response; status != http.StatusNoContent {
		t.Errorf("response status = %d, want 204", status)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("server did not shut down")
	}
}
