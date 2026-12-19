package r1profile

import (
	"context"
	"errors"
	"sync"
	"time"
)

// Concrete scheduler satisfies this small owned-resource lifecycle contract.
type R1Workers interface {
	StartR1(context.Context) error
	Drain(context.Context) error
}
type Lifecycle struct {
	start              sync.Mutex
	started            bool
	workers            R1Workers
	timeout            time.Duration
	ingress, producers func(context.Context) error
	closeDB            func() error
	cancel             context.CancelFunc
	once               sync.Once
	done               chan struct{}
	err                error
}

func NewLifecycle(workers R1Workers, timeout time.Duration, stopIngress, stopProducers func(context.Context) error, closeDB func() error) (*Lifecycle, error) {
	if workers == nil || timeout <= 0 || timeout > time.Minute || closeDB == nil {
		return nil, errors.New("r1_lifecycle_configuration_required")
	}
	return &Lifecycle{workers: workers, timeout: timeout, ingress: stopIngress, producers: stopProducers, closeDB: closeDB, done: make(chan struct{})}, nil
}

// Caller owns signal.NotifyContext (SIGTERM/SIGINT). Detaching cancellation
// preserves shutdown order: stop ingress/producers, cancel work, drain, DB last.
// Context values are retained; no production main/bot starts here.
func (s *Lifecycle) Run(signal context.Context) error {
	return s.RunWithStart(signal, nil)
}

// RunWithStart starts workers before invoking openIngress. The callback must
// only open the listener after worker initialization has succeeded.
func (s *Lifecycle) RunWithStart(signal context.Context, openIngress func() error) error {
	if signal == nil {
		return errors.New("r1_root_context_required")
	}
	s.start.Lock()
	if s.started {
		s.start.Unlock()
		return errors.New("r1_lifecycle_already_started")
	}
	work, cancel := context.WithCancel(context.WithoutCancel(signal))
	s.cancel = cancel
	if err := s.workers.StartR1(work); err != nil {
		cancel()
		s.start.Unlock()
		stop, release := context.WithTimeout(context.Background(), s.timeout)
		defer release()
		return errors.Join(err, boundedStop(stop, func(context.Context) error { return s.closeDB() }))
	}
	s.started = true
	s.start.Unlock()
	if signal.Err() == nil && openIngress != nil {
		if err := openIngress(); err != nil {
			stop, release := context.WithTimeout(context.WithoutCancel(signal), s.timeout)
			defer release()
			return errors.Join(err, s.Shutdown(stop))
		}
	}
	select {
	case <-s.done:
		return s.err
	case <-signal.Done():
	}
	stop, release := context.WithTimeout(context.WithoutCancel(signal), s.timeout)
	defer release()
	return s.Shutdown(stop)
}
func boundedStop(ctx context.Context, fn func(context.Context) error) error {
	if fn == nil {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- fn(ctx) }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}
func (s *Lifecycle) Shutdown(ctx context.Context) error {
	s.once.Do(func() {
		go func() {
			stop, release := context.WithTimeout(context.WithoutCancel(ctx), s.timeout)
			defer release()
			defer close(s.done)
			s.start.Lock()
			cancel, started := s.cancel, s.started
			s.start.Unlock()
			if !started {
				s.err = errors.New("r1_lifecycle_not_started")
				return
			}
			defer cancel()
			ingress := boundedStop(stop, s.ingress)
			producers := boundedStop(stop, s.producers)
			cancel()
			drained := boundedStop(stop, s.workers.Drain)
			if err := errors.Join(ingress, producers, drained); err != nil {
				s.err = err
				return
			}
			// On incomplete drain return failure, leaving DB open for pending consumers.
			s.err = boundedStop(stop, func(context.Context) error { return s.closeDB() })
		}()
	})
	select {
	case <-s.done:
		return s.err
	case <-ctx.Done():
		return ctx.Err()
	}
}
