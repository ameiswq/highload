package resilience

import (
	"log"
	"sync"
	"time"
)

// CircuitBreaker stops calling a broken dependency (Redis, Kafka) for a while.
//
//	closed:    calls are allowed, failures are counted
//	open:      after maxFailures failures in a row, calls are skipped for openTime
//	half-open: after openTime one call is allowed again; success closes the breaker,
//	           failure opens it again
type CircuitBreaker struct {
	mu          sync.Mutex
	name        string
	failures    int
	maxFailures int
	openTime    time.Duration
	openUntil   time.Time
}

func NewCircuitBreaker(name string, maxFailures int, openTime time.Duration) *CircuitBreaker {
	return &CircuitBreaker{
		name:        name,
		maxFailures: maxFailures,
		openTime:    openTime,
	}
}

// Allow returns false while the breaker is open.
func (b *CircuitBreaker) Allow() bool {
	b.mu.Lock()
	defer b.mu.Unlock()

	return time.Now().After(b.openUntil)
}

func (b *CircuitBreaker) Success() {
	b.mu.Lock()
	defer b.mu.Unlock()

	b.failures = 0
}

func (b *CircuitBreaker) Failure() {
	b.mu.Lock()
	defer b.mu.Unlock()

	b.failures++
	if b.failures >= b.maxFailures {
		b.openUntil = time.Now().Add(b.openTime)
		log.Printf("circuit breaker %s is OPEN for %s", b.name, b.openTime)
	}
}
