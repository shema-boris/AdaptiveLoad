package config

import (
	"strings"
	"testing"
	"time"

	"github.com/shema-boris/AdaptiveLoad/internal/balancer"
	"github.com/shema-boris/AdaptiveLoad/internal/health"
)

func TestDecode(t *testing.T) {
	const valid = "listen: '127.0.0.1:8080'\nbackends: ['http://localhost:8081/', 'https://[::1]:8443']\n"
	cfg, err := decode(strings.NewReader(valid))
	if err != nil || cfg.Listen != "127.0.0.1:8080" || len(cfg.Backends) != 2 || cfg.Health != health.Defaults() {
		t.Fatalf("decode valid config: %+v, %v", cfg, err)
	}
	if cfg.Routing != balancer.DefaultRouting() || cfg.Breaker != balancer.DefaultBreaker() {
		t.Fatal("legacy config did not retain the routing and breaker defaults")
	}
	for _, input := range []string{
		"", "listen: ':8080'\nbackends: []", valid + "unknown: true\n",
		valid + "---\n{}", valid + "listen: ':8080'\n",
	} {
		if _, err := decode(strings.NewReader(input)); err == nil {
			t.Errorf("accepted invalid YAML %q", input)
		}
	}
}

func TestRoutingAndBreakerSettings(t *testing.T) {
	const base = "listen: ':8080'\nbackends: ['http://localhost']\n"
	cfg, err := decode(strings.NewReader(base + "routing:\n  strategy: ewma\n  ewma_alpha: 0.5\n  load_sensitivity: 0\ncircuit_breaker:\n  cooldown: 1s\n  half_open_limit: 2\n"))
	wantRouting := balancer.RoutingSettings{Strategy: balancer.StrategyEWMA, EWMAAlpha: 0.5}
	wantBreaker := balancer.DefaultBreaker()
	wantBreaker.Cooldown, wantBreaker.HalfOpenLimit = time.Second, 2
	if err != nil || cfg.Routing != wantRouting || cfg.Breaker != wantBreaker {
		t.Fatalf("unexpected config %+v: %v", cfg, err)
	}
	for _, section := range []string{
		"routing:\n  strategy: unknown", "routing:\n  ewma_alpha: 0",
		"routing:\n  ewma_alpha: .nan", "routing:\n  ewma_alpha: 1.1",
		"routing:\n  load_sensitivity: -1", "routing:\n  load_sensitivity: .inf",
		"routing:\n  typo: 1", "circuit_breaker:\n  cooldown: 0s",
		"circuit_breaker:\n  failure_threshold: -1", "circuit_breaker:\n  half_open_limit: 0",
		"circuit_breaker:\n  half_open_successes: 0", "circuit_breaker:\n  cooldown: 5",
		"circuit_breaker:\n  failure_threshold: 1.5", "circuit_breaker:\n  half_open_limit: 2.0",
	} {
		if _, err := decode(strings.NewReader(base + section)); err == nil {
			t.Errorf("accepted invalid settings %q", section)
		}
	}
}

func TestHealthSettings(t *testing.T) {
	const base = "listen: ':8080'\nbackends: ['http://localhost']\nhealth:\n"
	cfg, err := decode(strings.NewReader(base + "  interval: 500ms\n  success_threshold: 3\n"))
	want := health.Defaults()
	want.Interval, want.SuccessThreshold = 500*time.Millisecond, 3
	if err != nil || cfg.Health != want {
		t.Fatalf("got %+v, %v; want %+v", cfg.Health, err, want)
	}
	for _, field := range []string{
		"interval: 0s", "timeout: -1s", "timeout: invalid", "timeout: 2",
		"failure_threshold: 0", "success_threshold: -1", "unexpected: true",
	} {
		if _, err := decode(strings.NewReader(base + "  " + field + "\n")); err == nil {
			t.Errorf("accepted invalid health field %q", field)
		}
	}
}

func TestValidateListen(t *testing.T) {
	for _, addr := range []string{":8080", "localhost:80", "[::1]:65535"} {
		if err := ValidateListen(addr); err != nil {
			t.Errorf("rejected %s: %v", addr, err)
		}
	}
	for _, addr := range []string{"", "localhost", ":http", ":0", ":65536", ":+12", "[localhost]:80", "bad_host:80", "http://localhost:80", "[]:80"} {
		if err := ValidateListen(addr); err == nil {
			t.Errorf("accepted invalid listener %q", addr)
		}
	}
}
