package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"math/rand/v2"
	"net"
	"slices"
	"sync"
	"time"

	"github.com/kanthorlabs/sag/internal/config"
	"github.com/kanthorlabs/sag/internal/core"
	"github.com/kanthorlabs/sag/internal/scrub"
	"github.com/kanthorlabs/sag/internal/secret"
	"github.com/kanthorlabs/sag/internal/secret/awssso"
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

type secretReloader interface {
	IdentityKey() [4]string
	ReplaceSecret(sec awssso.SSOSecret)
}

type depEntry struct {
	mu               sync.Mutex
	reloadMu         sync.Mutex
	name             string
	dep              core.Dependency
	state            depState
	onReady          []func()
	onUnavailable    []func()
	readyOnceWaiters []chan struct{}
	depStopped       bool
	parentCtx        context.Context
	lifecycleCancel  context.CancelFunc
	lifecycleDone    chan struct{}
}

func (e *depEntry) setState(s depState) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.state = s
}

func (e *depEntry) getState() depState {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.state
}

type DepSupervisor struct {
	mu             sync.Mutex
	entries        map[string]*depEntry
	log            *slog.Logger
	wg             sync.WaitGroup
	healthInterval time.Duration
}

func NewDepSupervisor(log *slog.Logger) *DepSupervisor {
	return &DepSupervisor{
		entries:        map[string]*depEntry{},
		log:            log,
		healthInterval: depHealthInterval,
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
	e.onUnavailable = append(e.onUnavailable, onUnavailable)
	e.mu.Unlock()
	s.launchLifecycle(ctx, e)
}

func (s *DepSupervisor) launchLifecycle(ctx context.Context, e *depEntry) {
	depCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	e.mu.Lock()
	e.parentCtx = ctx
	e.lifecycleCancel = cancel
	e.lifecycleDone = done
	e.mu.Unlock()
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer close(done)
		s.runLifecycle(depCtx, e)
		e.mu.Lock()
		if e.lifecycleDone == done {
			e.state = depStateStopped
		}
		e.mu.Unlock()
	}()
}

func (s *DepSupervisor) AddCallbacks(name string, onReady func(), onUnavailable func()) {
	s.mu.Lock()
	e, ok := s.entries[name]
	s.mu.Unlock()
	if !ok {
		return
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.onReady = append(e.onReady, onReady)
	e.onUnavailable = append(e.onUnavailable, onUnavailable)
}

func (s *DepSupervisor) runLifecycle(ctx context.Context, e *depEntry) {
	delay := depInitialDelay
	for {
		e.setState(depStateStarting)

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
			e.setState(depStateReconnecting)
			e.mu.Lock()
			cbs := e.onUnavailable
			e.mu.Unlock()
			for _, fn := range cbs {
				if fn != nil {
					fn()
				}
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
		e.setState(depStateReady)
		e.mu.Lock()
		readyCbs := e.onReady
		waiters := e.readyOnceWaiters
		e.readyOnceWaiters = nil
		e.mu.Unlock()
		for _, fn := range readyCbs {
			if fn != nil {
				fn()
			}
		}
		for _, ch := range waiters {
			select {
			case ch <- struct{}{}:
			default:
			}
		}
		delay = depInitialDelay

		if s.runHealth(ctx, e) {
			return
		}
		e.setState(depStateReconnecting)
		e.mu.Lock()
		unavailCbs := e.onUnavailable
		e.mu.Unlock()
		for _, fn := range unavailCbs {
			if fn != nil {
				fn()
			}
		}
		if !s.backoffWait(ctx, &delay) {
			return
		}
	}
}

func (s *DepSupervisor) runHealth(ctx context.Context, e *depEntry) (stopped bool) {
	ticker := time.NewTicker(s.healthInterval)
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
	e.depStopped = true
	e.mu.Unlock()
	e.setState(depStateStopping)

	start := time.Now()
	e.dep.Stop()
	elapsed := time.Since(start)
	s.log.Info("dependency stopped",
		"dep_name", e.name,
		"dep_kind", e.dep.Kind(),
		"dep_event", "stop",
		"dep_duration_ms", elapsed.Milliseconds(),
	)
	e.setState(depStateStopped)
}

func (s *DepSupervisor) Shutdown(cancel context.CancelFunc) {
	cancel()
	s.Wait()
	for _, name := range reverseNames(s.Names()) {
		s.Stop(name)
	}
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

func (s *DepSupervisor) Reload(ctx context.Context, name string, sec awssso.SSOSecret) error {
	s.mu.Lock()
	e, ok := s.entries[name]
	s.mu.Unlock()
	if !ok {
		return fmt.Errorf("dependency %s: not found", name)
	}
	e.reloadMu.Lock()
	defer e.reloadMu.Unlock()
	reloader, ok := e.dep.(secretReloader)
	if !ok {
		return fmt.Errorf("dependency %s: reload not supported", name)
	}
	current := reloader.IdentityKey()
	newKey := [4]string{sec.AccountId, sec.RoleName, sec.Region, sec.StartUrl}
	if current != newKey {
		return fmt.Errorf("dependency %s: secret identity mismatch", name)
	}
	e.mu.Lock()
	cancel := e.lifecycleCancel
	done := e.lifecycleDone
	parentCtx := e.parentCtx
	e.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if done != nil {
		select {
		case <-done:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	reloader.ReplaceSecret(sec)
	if parentCtx == nil {
		parentCtx = ctx
	}
	readyCh := make(chan struct{}, 1)
	e.mu.Lock()
	e.readyOnceWaiters = append(e.readyOnceWaiters, readyCh)
	e.mu.Unlock()
	s.launchLifecycle(parentCtx, e)
	select {
	case <-readyCh:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *DepSupervisor) startDeps(ctx context.Context, cfg *config.Config, creds map[string]secret.Credential, log *slog.Logger, scrubber scrub.Scrubber) []string {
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
			"name":     name,
			"target":   d.Target,
			"region":   d.Region,
			"profile":  d.Profile,
			"document": d.Document,
		}
		if d.Kind == "aws-ssm" {
			secName := "sag-dep-" + name + ".sso"
			cred, ok := creds[secName]
			if !ok {
				log.Error("dependency sso secret not loaded",
					"dep_name", name,
					"dep_kind", d.Kind,
					"dep_event", "start_failed",
					"secret", secName,
				)
				continue
			}
			var ssoSec awssso.SSOSecret
			if err := json.Unmarshal(cred.Reveal(), &ssoSec); err != nil {
				log.Error("dependency sso secret parse failed",
					"dep_name", name,
					"dep_kind", d.Kind,
					"dep_event", "start_failed",
				)
				continue
			}
			if ssoSec.AccessToken != "" {
				scrubber.Add(secret.NewCredential(name+"-sso-access", []byte(ssoSec.AccessToken)))
			}
			if ssoSec.RefreshToken != "" {
				scrubber.Add(secret.NewCredential(name+"-sso-refresh", []byte(ssoSec.RefreshToken)))
			}
			if ssoSec.ClientSecret != "" {
				scrubber.Add(secret.NewCredential(name+"-sso-client-secret", []byte(ssoSec.ClientSecret)))
			}
			dcfg["ssoSecret"] = ssoSec
			dcfg["scrubFn"] = func(v string) {
				scrubber.Add(secret.NewCredential(name+"-tok", []byte(v)))
			}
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
		outcome := make(chan struct{}, 1)
		signal := func() {
			select {
			case outcome <- struct{}{}:
			default:
			}
		}
		s.Start(ctx, name, signal, signal)
		awaitFirstOutcome(ctx, outcome, cfg.Defaults.Limits.ConnectTimeout)
		started = append(started, name)
	}
	return started
}

func awaitFirstOutcome(ctx context.Context, outcome <-chan struct{}, timeout time.Duration) {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case <-outcome:
	case <-timer.C:
	case <-ctx.Done():
	}
}

func reverseNames(names []string) []string {
	out := slices.Clone(names)
	slices.Reverse(out)
	return out
}
