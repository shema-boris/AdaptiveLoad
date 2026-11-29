package main

import (
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/shema-boris/AdaptiveLoad/internal/config"
	"github.com/shema-boris/AdaptiveLoad/internal/server"
)

func main() {
	listen := flag.String("listen", "127.0.0.1:8081", "listener address")
	id := flag.String("id", "backend-1", "backend identity returned in the response")
	delay := flag.Duration("delay", 0, "artificial response delay, such as 200ms")
	status := flag.Int("status", http.StatusOK, "response status, either 200 or an HTTP error (400–599)")
	statusFile := flag.String("status-file", "", "optional file containing the current regular response status")
	healthStatus := flag.Int("health-status", 0, "HEAD / status, or 0 to use -status")
	healthDelay := flag.Duration("health-delay", -1, "HEAD / delay, or -1ns to use -delay")
	healthFile := flag.String("health-status-file", "", "optional file containing the current HEAD / status")
	capacity := flag.Int("max-concurrency", 0, "maximum concurrent regular responses, or 0 for unlimited")
	flag.Parse()

	if err := config.ValidateListen(*listen); err != nil {
		log.Fatal(err)
	}
	if *delay < 0 || (*status != http.StatusOK && (*status < 400 || *status > 599)) {
		log.Fatal("delay must be non-negative and status must be 200 or 400–599")
	}
	if (*healthStatus != 0 && !validStatus(*healthStatus)) || *healthDelay < -1 {
		log.Fatal("health-status must be 0 or 200–599, and health-delay must be -1ns or non-negative")
	}
	if *capacity < 0 {
		log.Fatal("max-concurrency must be non-negative")
	}
	var slots chan struct{}
	if *capacity > 0 {
		slots = make(chan struct{}, *capacity)
	}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		responseDelay, code := *delay, *status
		isHealth := r.Method == http.MethodHead && r.URL.Path == "/"
		if !isHealth && slots != nil {
			select {
			case slots <- struct{}{}:
				defer func() { <-slots }()
			case <-r.Context().Done():
				return
			}
		}
		if isHealth {
			if *healthDelay >= 0 {
				responseDelay = *healthDelay
			}
			if *healthStatus != 0 {
				code = *healthStatus
			}
			if *healthFile != "" {
				code = readStatus(*healthFile)
			}
		} else if *statusFile != "" {
			code = readStatus(*statusFile)
		}
		if responseDelay > 0 {
			timer := time.NewTimer(responseDelay)
			defer timer.Stop()
			select {
			case <-r.Context().Done():
				return
			case <-timer.C:
			}
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("X-Backend-ID", *id)
		w.WriteHeader(code)
		fmt.Fprintln(w, *id)
	})
	if err := server.Run(*listen, handler); err != nil {
		log.Fatal(err)
	}
}

func validStatus(status int) bool {
	return status >= 200 && status <= 599
}

func readStatus(path string) int {
	raw, err := os.ReadFile(path)
	if err != nil {
		return http.StatusServiceUnavailable
	}
	code, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil || !validStatus(code) {
		return http.StatusServiceUnavailable
	}
	return code
}
