package balancer

import (
	"fmt"
	"math"
	"time"
)

const (
	StrategyRoundRobin       = "round_robin"
	StrategyLeastConnections = "least_connections"
	StrategyEWMA             = "ewma"
)

type RoutingSettings struct {
	Strategy        string  `yaml:"strategy"`
	EWMAAlpha       float64 `yaml:"ewma_alpha"`
	LoadSensitivity float64 `yaml:"load_sensitivity"`
}

func DefaultRouting() RoutingSettings {
	return RoutingSettings{Strategy: StrategyRoundRobin, EWMAAlpha: 0.2, LoadSensitivity: 1}
}

func (s RoutingSettings) Validate() error {
	switch s.Strategy {
	case StrategyRoundRobin, StrategyLeastConnections, StrategyEWMA:
	default:
		return fmt.Errorf("strategy must be round_robin, least_connections, or ewma")
	}
	if !(s.EWMAAlpha > 0 && s.EWMAAlpha <= 1) {
		return fmt.Errorf("ewma_alpha must be in (0, 1]")
	}
	if math.IsNaN(s.LoadSensitivity) || math.IsInf(s.LoadSensitivity, 0) || s.LoadSensitivity < 0 {
		return fmt.Errorf("load_sensitivity must be finite and non-negative")
	}
	return nil
}

type BreakerSettings struct {
	FailureThreshold  int
	Cooldown          time.Duration
	HalfOpenLimit     int
	HalfOpenSuccesses int
}

func DefaultBreaker() BreakerSettings {
	return BreakerSettings{FailureThreshold: 3, Cooldown: 10 * time.Second, HalfOpenLimit: 1, HalfOpenSuccesses: 2}
}

func (s BreakerSettings) Validate() error {
	if s.FailureThreshold <= 0 || s.HalfOpenLimit <= 0 || s.HalfOpenSuccesses <= 0 || s.Cooldown <= 0 {
		return fmt.Errorf("failure_threshold, cooldown, half_open_limit, and half_open_successes must be positive")
	}
	return nil
}
