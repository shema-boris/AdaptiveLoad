package main

import (
	"flag"
	"log"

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
	handler := proxy.New(cfg.Backends)
	err = server.Run(cfg.Listen, handler)
	handler.CloseIdleConnections()
	if err != nil {
		log.Fatal(err)
	}
}
