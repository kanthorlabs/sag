package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math/rand/v2"
	"net"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/kanthorlabs/sag/internal/config"
	"github.com/kanthorlabs/sag/internal/core"
	"github.com/kanthorlabs/sag/internal/depstatus"
	"github.com/kanthorlabs/sag/internal/depstore"
	"github.com/kanthorlabs/sag/internal/scrub"
	"github.com/kanthorlabs/sag/internal/secret"
	"github.com/kanthorlabs/sag/internal/secret/awssso"
)

type depState int

const (
	depStateStopped       depState = iota
	depStateStarting      depState = iota
	depStateReady         depState = iota
	depStateReconnecting  depState = iota
	depStateLoginRequired depState = iota
	depStateStopping      depState = iota
)

const (
	depHealthInterval  = 30 * time.Second
	depInitialDelay    = 1 * time.Second
	depMaxDelay        = 60 * time.Second
	depJitterFactor    = 0.25
	depRenewBefore     = 10 * time.Minute
	depRenewalRetry    = 60 * time.Second
	depRefreshCooldown = 60 * time.Second
	depRefreshTimeout  = 30 * time.Second
)

type secretReloader interface {
	IdentityKey() [4]string
	ReplaceSecret(sec awssso.SSOSecret)
}

type depRenewer interface {
	Deadlines() awssso.Deadlines
	Renew(ctx context.Context, force bool) (bool, error)
	Document() awssso.SSOSecret
}

type tokenObserverDep interface {
	SetTokenObserver(func(awssso.SSOSecret))
}

type depEntry struct {
	mu                sync.Mutex
	stateCond         *sync.Cond
	reloadMu          sync.Mutex
	name              string
	dep               core.Dependency
	state             depState
	lastError         string
	lastForcedRenewal time.Time
	onReady           []func()
	onUnavailable     []func()
	reloadWaiters     []chan error
	depStopped        bool
	parentCtx         context.Context
	lifecycleCancel   context.CancelFunc
	lifecycleDone     chan struct{}
}

func (e *depEntry) transition(s depState, errCode string) {
	e.mu.Lock()
	e.state = s
	e.lastError = errCode
	e.stateCond.Broadcast()
	e.mu.Unlock()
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
	store          *depstore.Store
	now            func() time.Time
	timerAfter     func(time.Duration) <-chan time.Time
}

func NewDepSupervisor(log *slog.Logger) *DepSupervisor {
	return &DepSupervisor{
		entries:        map[string]*depEntry{},
		log:            log,
		healthInterval: depHealthInterval,
		now:            time.Now,
		timerAfter:     time.After,
	}
}

func (s *DepSupervisor) Wait() {
	s.wg.Wait()
}

func (s *DepSupervisor) Add(name string, dep core.Dependency) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e := &depEntry{name: name, dep: dep, state: depStateStopped}
	e.stateCond = sync.NewCond(&e.mu)
	s.entries[name] = e
	if obs, ok := dep.(tokenObserverDep); ok && s.store != nil {
		store := s.store
		log := s.log
		var storeMu sync.Mutex
		obs.SetTokenObserver(func(doc awssso.SSOSecret) {
			storeMu.Lock()
			defer storeMu.Unlock()
			if wErr := store.Write(name, doc); wErr != nil {
				log.Warn("dependency store write failed",
					"dep_name", name,
					"error", wErr.Error(),
				)
			}
		})
	}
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
	if _, ok := e.dep.(depRenewer); ok {
		s.startRenewalTimer(ctx, e)
	}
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
			if e.state != depStateLoginRequired {
				e.state = depStateStopped
				e.stateCond.Broadcast()
			}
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
		e.transition(depStateStarting, e.lastErrorUnlocked())

		start := time.Now()
		err := e.dep.Start(ctx)
		elapsed := time.Since(start)

		if err != nil {
			if errors.Is(err, awssso.ErrSSOExpired) {
				s.log.Info("dependency login required",
					"dep_name", e.name,
					"dep_kind", e.dep.Kind(),
					"dep_event", depstatus.StateLoginRequired,
					"dep_duration_ms", elapsed.Milliseconds(),
				)
				e.transition(depStateLoginRequired, depstatus.ErrorSessionEnded)
				e.mu.Lock()
				cbs := e.onUnavailable
				waiters := e.reloadWaiters
				e.reloadWaiters = nil
				e.mu.Unlock()
				for _, fn := range cbs {
					if fn != nil {
						fn()
					}
				}
				notifyReloadWaiters(waiters, depstatus.ErrLoginRequired)
				return
			}
			s.log.Error("dependency start failed",
				"dep_name", e.name,
				"dep_kind", e.dep.Kind(),
				"dep_event", "start_failed",
				"dep_duration_ms", elapsed.Milliseconds(),
				"error", err.Error(),
			)
			errCode := mapStartErrCode(err)
			e.transition(depStateReconnecting, errCode)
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
			"dep_event", depstatus.StateReady,
			"dep_duration_ms", elapsed.Milliseconds(),
		)
		e.transition(depStateReady, "")
		e.mu.Lock()
		readyCbs := e.onReady
		waiters := e.reloadWaiters
		e.reloadWaiters = nil
		e.mu.Unlock()
		for _, fn := range readyCbs {
			if fn != nil {
				fn()
			}
		}
		notifyReloadWaiters(waiters, nil)
		delay = depInitialDelay

		loginRequired, stopped := s.runHealth(ctx, e)
		if stopped {
			return
		}
		if loginRequired {
			s.log.Info("dependency login required",
				"dep_name", e.name,
				"dep_kind", e.dep.Kind(),
				"dep_event", depstatus.StateLoginRequired,
			)
			e.transition(depStateLoginRequired, depstatus.ErrorSessionEnded)
			e.mu.Lock()
			cbs := e.onUnavailable
			e.mu.Unlock()
			for _, fn := range cbs {
				if fn != nil {
					fn()
				}
			}
			return
		}
		s.log.Info("dependency reconnecting",
			"dep_name", e.name,
			"dep_kind", e.dep.Kind(),
			"dep_event", depstatus.StateReconnecting,
		)
		e.transition(depStateReconnecting, e.lastErrorUnlocked())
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

func (e *depEntry) lastErrorUnlocked() string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.lastError
}

func (s *DepSupervisor) runHealth(ctx context.Context, e *depEntry) (loginRequired bool, stopped bool) {
	ticker := time.NewTicker(s.healthInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return false, true
		case <-ticker.C:
			start := time.Now()
			err := e.dep.Health(ctx)
			elapsed := time.Since(start)
			if err != nil {
				if errors.Is(err, awssso.ErrSSOExpired) {
					return true, false
				}
				s.log.Warn("dependency unhealthy",
					"dep_name", e.name,
					"dep_kind", e.dep.Kind(),
					"dep_event", "unhealthy",
					"dep_duration_ms", elapsed.Milliseconds(),
					"error", err.Error(),
				)
				errCode := mapStartErrCode(err)
				e.mu.Lock()
				e.lastError = errCode
				e.mu.Unlock()
				return false, false
			}
		}
	}
}

func (s *DepSupervisor) startRenewalTimer(ctx context.Context, e *depEntry) {
	renewer, ok := e.dep.(depRenewer)
	if !ok {
		return
	}
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		for {
			dl := renewer.Deadlines()
			wait := s.nextRenewalWait(dl)

			select {
			case <-ctx.Done():
				return
			case <-s.timerAfter(wait):
			}

			e.mu.Lock()
			st := e.state
			e.mu.Unlock()
			if st == depStateLoginRequired || st == depStateStopped || st == depStateStopping {
				select {
				case <-ctx.Done():
					return
				case <-s.timerAfter(depRenewalRetry):
					continue
				}
			}

			e.reloadMu.Lock()

			e.mu.Lock()
			st = e.state
			e.mu.Unlock()
			if st == depStateLoginRequired || st == depStateStopped || st == depStateStopping {
				e.reloadMu.Unlock()
				select {
				case <-ctx.Done():
					return
				case <-s.timerAfter(depRenewalRetry):
					continue
				}
			}

			_, err := renewer.Renew(ctx, true)
			if err != nil {
				e.reloadMu.Unlock()
				if errors.Is(err, awssso.ErrSSOExpired) {
					e.mu.Lock()
					cancel := e.lifecycleCancel
					e.mu.Unlock()
					s.log.Info("dependency login required",
						"dep_name", e.name,
						"dep_kind", e.dep.Kind(),
						"dep_event", depstatus.StateLoginRequired,
					)
					e.transition(depStateLoginRequired, depstatus.ErrorSessionEnded)
					if cancel != nil {
						cancel()
					}
					select {
					case <-ctx.Done():
						return
					case <-s.timerAfter(depRenewalRetry):
						continue
					}
				}
				s.log.Warn("dependency renewal failed",
					"dep_name", e.name,
					"dep_kind", e.dep.Kind(),
					"dep_event", "renewal_failed",
					"error", err.Error(),
				)
				e.mu.Lock()
				e.lastError = depstatus.ErrorRenewalFailed
				e.mu.Unlock()
				select {
				case <-ctx.Done():
					return
				case <-s.timerAfter(depRenewalRetry):
					continue
				}
			}

			e.reloadMu.Unlock()
		}
	}()
}

func (s *DepSupervisor) nextRenewalWait(dl awssso.Deadlines) time.Duration {
	var earliest time.Time
	if !dl.AccessToken.IsZero() {
		earliest = dl.AccessToken
	}
	if !dl.RoleCredentials.IsZero() {
		if earliest.IsZero() || dl.RoleCredentials.Before(earliest) {
			earliest = dl.RoleCredentials
		}
	}
	if earliest.IsZero() {
		return depRenewalRetry
	}
	renewAt := earliest.Add(-depRenewBefore)
	wait := renewAt.Sub(s.now())
	if wait < 0 {
		return 0
	}
	return wait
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
	e.transition(depStateStopping, "")

	start := time.Now()
	e.dep.Stop()
	elapsed := time.Since(start)
	s.log.Info("dependency stopped",
		"dep_name", e.name,
		"dep_kind", e.dep.Kind(),
		"dep_event", "stop",
		"dep_duration_ms", elapsed.Milliseconds(),
	)
	e.transition(depStateStopped, "")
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

	if s.store != nil {
		if renewer, ok := e.dep.(depRenewer); ok {
			doc := renewer.Document()
			if wErr := s.store.Write(e.name, doc); wErr != nil {
				s.log.Warn("dependency store write failed",
					"dep_name", e.name,
					"error", wErr.Error(),
				)
			}
		}
	}

	if parentCtx == nil {
		parentCtx = ctx
	}
	resultCh := make(chan error, 1)
	e.mu.Lock()
	e.reloadWaiters = append(e.reloadWaiters, resultCh)
	e.mu.Unlock()
	s.launchLifecycle(parentCtx, e)
	select {
	case err := <-resultCh:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func notifyReloadWaiters(waiters []chan error, result error) {
	for _, ch := range waiters {
		select {
		case ch <- result:
		default:
		}
	}
}

func (s *DepSupervisor) Entries() []depstatus.Entry {
	names := s.Names()
	result := make([]depstatus.Entry, 0, len(names))
	for _, name := range names {
		s.mu.Lock()
		e, ok := s.entries[name]
		s.mu.Unlock()
		if !ok {
			continue
		}
		result = append(result, s.makeEntry(e))
	}
	return result
}

func (s *DepSupervisor) Refresh(ctx context.Context, name string) (depstatus.Entry, error) {
	s.mu.Lock()
	e, ok := s.entries[name]
	s.mu.Unlock()
	if !ok {
		return depstatus.Entry{}, fmt.Errorf("dependency %s: %w", name, depstatus.ErrNotFound)
	}

	e.reloadMu.Lock()

	e.mu.Lock()
	now := s.now()
	sinceLast := now.Sub(e.lastForcedRenewal)
	e.mu.Unlock()

	if sinceLast < depRefreshCooldown {
		e.reloadMu.Unlock()
		return s.makeEntry(e), nil
	}

	e.mu.Lock()
	e.lastForcedRenewal = now
	st := e.state
	e.mu.Unlock()

	renewer, hasRenewer := e.dep.(depRenewer)

	needRelaunch := false

	if st == depStateLoginRequired {
		startErr := e.dep.Start(ctx)
		if startErr == nil {
			needRelaunch = true
		} else if errors.Is(startErr, awssso.ErrSSOExpired) {
			e.transition(depStateLoginRequired, depstatus.ErrorSessionEnded)
		}
	} else if hasRenewer {
		_, err := renewer.Renew(ctx, true)
		if err != nil {
			if errors.Is(err, awssso.ErrSSOExpired) {
				e.mu.Lock()
				cancel := e.lifecycleCancel
				e.mu.Unlock()
				e.transition(depStateLoginRequired, depstatus.ErrorSessionEnded)
				if cancel != nil {
					cancel()
				}
			} else {
				e.mu.Lock()
				e.lastError = depstatus.ErrorRenewalFailed
				e.mu.Unlock()
			}
		} else {
			if st != depStateReady {
				needRelaunch = true
			}
		}
	}

	if needRelaunch {
		e.mu.Lock()
		cancel := e.lifecycleCancel
		done := e.lifecycleDone
		parentCtx := e.parentCtx
		if parentCtx == nil {
			parentCtx = ctx
		}
		e.mu.Unlock()
		if cancel != nil {
			cancel()
		}
		if done != nil {
			select {
			case <-done:
			case <-ctx.Done():
				e.reloadMu.Unlock()
				return s.makeEntry(e), ctx.Err()
			}
		}
		s.launchLifecycle(parentCtx, e)
	}

	e.reloadMu.Unlock()

	timeoutCtx, timeoutCancel := context.WithTimeout(ctx, depRefreshTimeout)
	timeoutCh := make(chan struct{})
	go func() {
		<-timeoutCtx.Done()
		e.mu.Lock()
		e.stateCond.Broadcast()
		e.mu.Unlock()
		close(timeoutCh)
	}()

	e.mu.Lock()
	for e.state != depStateReady && e.state != depStateLoginRequired {
		if timeoutCtx.Err() != nil {
			break
		}
		e.stateCond.Wait()
	}
	e.mu.Unlock()
	timeoutCancel()
	<-timeoutCh

	return s.makeEntry(e), nil
}

func (s *DepSupervisor) makeEntry(e *depEntry) depstatus.Entry {
	e.mu.Lock()
	st := e.state
	lastErr := e.lastError
	e.mu.Unlock()

	ent := depstatus.Entry{
		Name:      e.name,
		Kind:      e.dep.Kind(),
		State:     depStateString(st),
		LastError: lastErr,
	}

	if st == depStateLoginRequired {
		ent.LoginCommand = depstatus.LoginCommand
	}

	if r, ok := e.dep.(depRenewer); ok {
		dl := r.Deadlines()
		ent.AccessTokenExpiresAt = formatDeadline(dl.AccessToken)
		ent.RoleCredentialsExpiresAt = formatDeadline(dl.RoleCredentials)
		ent.ClientRegistrationExpiresAt = formatDeadline(dl.ClientRegistration)
	}

	return ent
}

func depStateString(s depState) string {
	switch s {
	case depStateStarting:
		return depstatus.StateStarting
	case depStateReady:
		return depstatus.StateReady
	case depStateReconnecting:
		return depstatus.StateReconnecting
	case depStateLoginRequired:
		return depstatus.StateLoginRequired
	case depStateStopping, depStateStopped:
		return depstatus.StateStopped
	}
	return depstatus.StateStopped
}

func formatDeadline(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

func mapStartErrCode(err error) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, awssso.ErrSSOExpired) {
		return depstatus.ErrorSessionEnded
	}
	msg := err.Error()
	if strings.Contains(msg, "aws ssm: access denied") {
		return depstatus.ErrorSSMAccessDenied
	}
	if strings.Contains(msg, "unreachable") || strings.Contains(msg, "NoSuchTarget") {
		return depstatus.ErrorSSMTargetUnreachable
	}
	return depstatus.ErrorStartFailed
}

func (s *DepSupervisor) startDeps(ctx context.Context, cfg *config.Config, creds map[string]secret.Credential, log *slog.Logger, scrubber scrub.Scrubber) []string {
	depNames := slices.Sorted(maps.Keys(cfg.Dependencies))
	if s.store != nil {
		if err := s.store.Prune(depNames); err != nil {
			log.Warn("dependency store prune failed", "error", err.Error())
		}
	}
	started := make([]string, 0, len(cfg.Dependencies))
	for _, name := range depNames {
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

			if s.store != nil {
				selected := s.selectFromStore(log, name, ssoSec)
				ssoSec = selected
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

func (s *DepSupervisor) selectFromStore(log *slog.Logger, name string, fromSecret awssso.SSOSecret) awssso.SSOSecret {
	stored, found, err := s.store.Read(name)
	if err != nil {
		log.Warn("dependency store ignored", "dep_name", name, "error", err.Error())
		return fromSecret
	}
	return depstore.Select(fromSecret, stored, found)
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
