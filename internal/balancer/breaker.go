package balancer

import "time"

type Circuit string

const (
	Closed   Circuit = "CLOSED"
	Open     Circuit = "OPEN"
	HalfOpen Circuit = "HALF_OPEN"
)

type Outcome uint8

const (
	Neutral Outcome = iota
	Success
	Failure
)

type circuitBreaker struct {
	state          Circuit
	generation     uint64
	failures       int
	trialSuccesses int
	trialsInFlight int
	retryAt        time.Time
	lastTransition time.Time
}

func (c *circuitBreaker) canAdmit(now time.Time, s BreakerSettings) bool {
	switch c.state {
	case Open:
		return !now.Before(c.retryAt) && c.trialsInFlight < s.HalfOpenLimit
	case HalfOpen:
		return c.trialSuccesses < s.HalfOpenSuccesses && c.trialsInFlight < s.HalfOpenLimit
	default:
		return true
	}
}

func (c *circuitBreaker) transition(state Circuit, now time.Time, s BreakerSettings) {
	c.state = state
	c.generation++
	c.lastTransition = now
	c.failures = 0
	c.trialSuccesses = 0
	c.retryAt = time.Time{}
	if state == Open {
		c.retryAt = now.Add(s.Cooldown)
	}
}

func (c *circuitBreaker) complete(a Assignment, outcome Outcome, now time.Time, s BreakerSettings) {
	if a.Trial {
		c.trialsInFlight--
	}
	// Older requests still release their slots but cannot change a newer circuit.
	if a.generation == c.generation {
		switch c.state {
		case Closed:
			switch outcome {
			case Success:
				c.failures = 0
			case Failure:
				c.failures++
				if c.failures >= s.FailureThreshold {
					c.transition(Open, now, s)
				}
			}
		case HalfOpen:
			switch outcome {
			case Failure:
				c.transition(Open, now, s)
			case Success:
				if c.trialSuccesses < s.HalfOpenSuccesses {
					c.trialSuccesses++
				}
			}
		}
	}
	// Wait for outstanding trials so a late failure can still veto recovery.
	if c.state == HalfOpen && c.trialSuccesses >= s.HalfOpenSuccesses && c.trialsInFlight == 0 {
		c.transition(Closed, now, s)
	}
}
