package main

import (
	"context"
	"flag"
	"log"
	"os"
	"os/signal"
	"syscall"

	"github.com/shema-boris/AdaptiveLoad/internal/config"
	"github.com/shema-boris/AdaptiveLoad/internal/proxy"
	"github.com/shema-boris/AdaptiveLoad/internal/server"
)

func main() {
	path := flag.String("config", "config.yaml", "path to the YAML configuration")
	flag.Parse()

	cfg, err := config.Load(*path)
	if err != nil {
		log.Fatal(err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	handler := proxy.NewWithHealth(cfg.Backends, cfg.Health)
	monitorDone := make(chan struct{})
	go func() {
		defer close(monitorDone)
		handler.Monitor(ctx)
	}()
	err = server.RunContext(ctx, cfg.Listen, handler)
	stop()
	<-monitorDone
	handler.CloseIdleConnections()
	if err != nil {
		log.Fatal(err)
	}
}
