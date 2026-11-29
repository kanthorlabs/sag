package daemon

import (
	"context"
	"log/slog"
	"maps"
	"math/rand/v2"
	"net"
	"slices"
	"sync"
	"time"

	"github.com/kanthorlabs/sag/internal/config"
	"github.com/kanthorlabs/sag/internal/core"
	"github.com/kanthorlabs/sag/internal/secret"
)

type depState int

const (
	depStateStopped      depState = iota
	depStateStarting     depState = iota
	depStateReady        depState = iota
	depStateReconnecting depState = iota
	depStateStopping     depState = iota
)

const (
	depHealthInterval = 30 * time.Second
	depInitialDelay   = 1 * time.Second
	depMaxDelay       = 60 * time.Second
	depJitterFactor   = 0.25
)

type depEntry struct {
	mu         sync.Mutex
	name       string
	dep        core.Dependency
	state      depState
	onReady    []func()
	depStopped bool
}

func (e *depEntry) setState(s depState) {
	e.state = s
}

func (e *depEntry) getState() depState {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.state
}

type DepSupervisor struct {
	mu      sync.Mutex
	entries map[string]*depEntry
	log     *slog.Logger
	wg      sync.WaitGroup
}

func NewDepSupervisor(log *slog.Logger) *DepSupervisor {
	return &DepSupervisor{
		entries: map[string]*depEntry{},
		log:     log,
	}
}

func (s *DepSupervisor) Wait() {
	s.wg.Wait()
}

func (s *DepSupervisor) Add(name string, dep core.Dependency) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.entries[name] = &depEntry{name: name, dep: dep, state: depStateStopped}
}

func (s *DepSupervisor) Names() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	names := make([]string, 0, len(s.entries))
	for n := range s.entries {
		names = append(names, n)
	}
	slices.Sort(names)
	return names
}

func (s *DepSupervisor) Start(ctx context.Context, name string, onReady func(), onUnavailable func()) {
	s.mu.Lock()
	e, ok := s.entries[name]
	s.mu.Unlock()
	if !ok {
		return
	}
	e.mu.Lock()
	e.onReady = append(e.onReady, onReady)
	e.mu.Unlock()
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		s.runLifecycle(ctx, e, onUnavailable)
	}()
}

func (s *DepSupervisor) runLifecycle(ctx context.Context, e *depEntry, onUnavailable func()) {
	defer func() {
		e.mu.Lock()
		e.setState(depStateStopped)
		e.mu.Unlock()
	}()
	delay := depInitialDelay
	for {
		e.mu.Lock()
		e.setState(depStateStarting)
		e.mu.Unlock()

		start := time.Now()
		err := e.dep.Start(ctx)
		elapsed := time.Since(start)

		if err != nil {
			s.log.Error("dependency start failed",
				"dep_name", e.name,
				"dep_kind", e.dep.Kind(),
				"dep_event", "start_failed",
				"dep_duration_ms", elapsed.Milliseconds(),
				"error", err.Error(),
			)
			e.mu.Lock()
			e.setState(depStateReconnecting)
			e.mu.Unlock()
			if onUnavailable != nil {
				onUnavailable()
			}
			if !s.backoffWait(ctx, &delay) {
				return
			}
			continue
		}

		s.log.Info("dependency ready",
			"dep_name", e.name,
			"dep_kind", e.dep.Kind(),
			"dep_event", "ready",
			"dep_duration_ms", elapsed.Milliseconds(),
		)
		e.mu.Lock()
		e.setState(depStateReady)
		callbacks := e.onReady
		e.mu.Unlock()
		for _, fn := range callbacks {
			if fn != nil {
				fn()
			}
		}
		delay = depInitialDelay

		if s.runHealth(ctx, e, onUnavailable) {
			return
		}
		e.mu.Lock()
		e.setState(depStateReconnecting)
		e.mu.Unlock()
		if onUnavailable != nil {
			onUnavailable()
		}
		if !s.backoffWait(ctx, &delay) {
			return
		}
	}
}

func (s *DepSupervisor) runHealth(ctx context.Context, e *depEntry, onUnavailable func()) (stopped bool) {
	ticker := time.NewTicker(depHealthInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return true
		case <-ticker.C:
			start := time.Now()
			err := e.dep.Health(ctx)
			elapsed := time.Since(start)
			if err != nil {
				s.log.Warn("dependency unhealthy",
					"dep_name", e.name,
					"dep_kind", e.dep.Kind(),
					"dep_event", "unhealthy",
					"dep_duration_ms", elapsed.Milliseconds(),
					"error", err.Error(),
				)
				return false
			}
		}
	}
}

func (s *DepSupervisor) backoffWait(ctx context.Context, delay *time.Duration) bool {
	jitter := time.Duration(float64(*delay) * depJitterFactor * (2*rand.Float64() - 1))
	wait := *delay + jitter
	if wait < 0 {
		wait = 0
	}
	s.log.Info("dependency reconnect scheduled",
		"dep_event", "reconnect",
		"wait_ms", wait.Milliseconds(),
	)
	select {
	case <-ctx.Done():
		return false
	case <-time.After(wait):
	}
	next := *delay * 2
	if next > depMaxDelay {
		next = depMaxDelay
	}
	*delay = next
	return true
}

func (s *DepSupervisor) Stop(name string) {
	s.mu.Lock()
	e, ok := s.entries[name]
	s.mu.Unlock()
	if !ok {
		return
	}
	e.mu.Lock()
	if e.depStopped {
		e.mu.Unlock()
		return
	}
	e.setState(depStateStopping)
	e.depStopped = true
	e.mu.Unlock()

	start := time.Now()
	e.dep.Stop()
	elapsed := time.Since(start)
	s.log.Info("dependency stopped",
		"dep_name", e.name,
		"dep_kind", e.dep.Kind(),
		"dep_event", "stop",
		"dep_duration_ms", elapsed.Milliseconds(),
	)
	e.mu.Lock()
	e.setState(depStateStopped)
	e.mu.Unlock()
}

func (s *DepSupervisor) DialContext(name string, ctx context.Context, network, addr string) (net.Conn, error) {
	s.mu.Lock()
	e, ok := s.entries[name]
	s.mu.Unlock()
	if !ok {
		return nil, core.NewError(core.CodeResourceUnavailable, "resource unavailable")
	}
	if e.getState() != depStateReady {
		return nil, core.NewError(core.CodeResourceUnavailable, "resource unavailable")
	}
	return e.dep.DialContext(ctx, network, addr)
}

func (s *DepSupervisor) IsReady(name string) bool {
	s.mu.Lock()
	e, ok := s.entries[name]
	s.mu.Unlock()
	if !ok {
		return false
	}
	return e.getState() == depStateReady
}

func (s *DepSupervisor) startDeps(ctx context.Context, cfg *config.Config, _ map[string]secret.Credential, log *slog.Logger) []string {
	started := make([]string, 0, len(cfg.Dependencies))
	for _, name := range slices.Sorted(maps.Keys(cfg.Dependencies)) {
		d := cfg.Dependencies[name]
		factory, ok := core.LookupDep(d.Kind)
		if !ok {
			log.Error("dependency kind not registered",
				"dep_name", name,
				"dep_kind", d.Kind,
				"dep_event", "start_failed",
			)
			continue
		}
		dcfg := core.DependencyConfig{
			"target":   d.Target,
			"region":   d.Region,
			"profile":  d.Profile,
			"document": d.Document,
		}
		dep, err := factory.Open(dcfg, nil)
		if err != nil {
			log.Error("dependency open failed",
				"dep_name", name,
				"dep_kind", d.Kind,
				"dep_event", "start_failed",
				"error", err.Error(),
			)
			continue
		}
		s.Add(name, dep)
		s.Start(ctx, name, nil, nil)
		started = append(started, name)
	}
	return started
}

func reverseNames(names []string) []string {
	out := slices.Clone(names)
	slices.Reverse(out)
	return out
}
