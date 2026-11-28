package main

import (
	"flag"
	"fmt"
	"log"
	"net/http"
	"time"

	"github.com/shema-boris/AdaptiveLoad/internal/config"
	"github.com/shema-boris/AdaptiveLoad/internal/server"
)

func main() {
	listen := flag.String("listen", "127.0.0.1:8081", "listener address")
	id := flag.String("id", "backend-1", "backend identity returned in the response")
	delay := flag.Duration("delay", 0, "artificial response delay, such as 200ms")
	status := flag.Int("status", http.StatusOK, "response status, either 200 or an HTTP error (400–599)")
	flag.Parse()

	if err := config.ValidateListen(*listen); err != nil {
		log.Fatal(err)
	}
	if *delay < 0 || (*status != http.StatusOK && (*status < 400 || *status > 599)) {
		log.Fatal("delay must be non-negative and status must be 200 or 400–599")
	}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if *delay > 0 {
			timer := time.NewTimer(*delay)
			defer timer.Stop()
			select {
			case <-r.Context().Done():
				return
			case <-timer.C:
			}
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("X-Backend-ID", *id)
		w.WriteHeader(*status)
		fmt.Fprintln(w, *id)
	})
	if err := server.Run(*listen, handler); err != nil {
		log.Fatal(err)
	}
}
