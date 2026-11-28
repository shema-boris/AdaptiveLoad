package config

import (
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/shema-boris/AdaptiveLoad/internal/backend"
	"github.com/shema-boris/AdaptiveLoad/internal/balancer"
	"github.com/shema-boris/AdaptiveLoad/internal/health"
	"gopkg.in/yaml.v3"
)

type Config struct {
	Listen   string
	Backends []url.URL
	Health   health.Settings
	Routing  balancer.RoutingSettings
	Breaker  balancer.BreakerSettings
}

// yamlInt rejects floats, which yaml.v3 otherwise truncates when decoding into int.
type yamlInt int

func (n *yamlInt) UnmarshalYAML(node *yaml.Node) error {
	if node.ShortTag() != "!!int" {
		return fmt.Errorf("line %d: expected an integer", node.Line)
	}
	var value int
	if err := node.Decode(&value); err != nil {
		return err
	}
	*n = yamlInt(value)
	return nil
}

func ValidateListen(addr string) error {
	host, port, err := net.SplitHostPort(addr)
	if err != nil || !backend.ValidPort(port) ||
		(host != "" && !backend.ValidHost(host)) ||
		(strings.HasPrefix(addr, "[") && !strings.Contains(host, ":")) {
		return fmt.Errorf("invalid listen address %q: expected host:port or :port with port 1–65535", addr)
	}
	return nil
}

func Load(path string) (Config, error) {
	file, err := os.Open(path)
	if err != nil {
		return Config{}, err
	}
	defer file.Close()
	return decode(file)
}

func decode(r io.Reader) (Config, error) {
	var raw struct {
		Listen   string                   `yaml:"listen"`
		Backends []string                 `yaml:"backends"`
		Health   health.Settings          `yaml:"health"`
		Routing  balancer.RoutingSettings `yaml:"routing"`
		Breaker  struct {
			FailureThreshold  yamlInt       `yaml:"failure_threshold"`
			Cooldown          time.Duration `yaml:"cooldown"`
			HalfOpenLimit     yamlInt       `yaml:"half_open_limit"`
			HalfOpenSuccesses yamlInt       `yaml:"half_open_successes"`
		} `yaml:"circuit_breaker"`
	}
	raw.Health = health.Defaults()
	raw.Routing = balancer.DefaultRouting()
	defaultBreaker := balancer.DefaultBreaker()
	raw.Breaker.FailureThreshold = yamlInt(defaultBreaker.FailureThreshold)
	raw.Breaker.Cooldown = defaultBreaker.Cooldown
	raw.Breaker.HalfOpenLimit = yamlInt(defaultBreaker.HalfOpenLimit)
	raw.Breaker.HalfOpenSuccesses = yamlInt(defaultBreaker.HalfOpenSuccesses)
	decoder := yaml.NewDecoder(r)
	decoder.KnownFields(true)
	if err := decoder.Decode(&raw); err != nil {
		return Config{}, fmt.Errorf("decode config: %w", err)
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return Config{}, fmt.Errorf("config must contain exactly one YAML document")
	}
	if err := ValidateListen(raw.Listen); err != nil {
		return Config{}, err
	}
	if len(raw.Backends) == 0 {
		return Config{}, fmt.Errorf("configure at least one backend")
	}
	if err := raw.Health.Validate(); err != nil {
		return Config{}, fmt.Errorf("invalid health settings: %w", err)
	}
	if err := raw.Routing.Validate(); err != nil {
		return Config{}, fmt.Errorf("invalid routing settings: %w", err)
	}
	breaker := balancer.BreakerSettings{
		FailureThreshold: int(raw.Breaker.FailureThreshold), Cooldown: raw.Breaker.Cooldown,
		HalfOpenLimit: int(raw.Breaker.HalfOpenLimit), HalfOpenSuccesses: int(raw.Breaker.HalfOpenSuccesses),
	}
	if err := breaker.Validate(); err != nil {
		return Config{}, fmt.Errorf("invalid circuit breaker settings: %w", err)
	}
	cfg := Config{Listen: raw.Listen, Health: raw.Health, Routing: raw.Routing, Breaker: breaker}
	for i, rawURL := range raw.Backends {
		target, err := backend.Parse(rawURL)
		if err != nil {
			return Config{}, fmt.Errorf("backend %d: %w", i+1, err)
		}
		cfg.Backends = append(cfg.Backends, target)
	}
	return cfg, nil
}
