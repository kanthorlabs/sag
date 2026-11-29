package daemon

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"github.com/kanthorlabs/sag/internal/config"
	"github.com/kanthorlabs/sag/internal/inventory"
	"github.com/kanthorlabs/sag/internal/scrub"
	"github.com/kanthorlabs/sag/internal/secret"
)

type countingLoader struct {
	mu    sync.Mutex
	calls map[string]int
	items map[string]string
	err   error
}

func newCountingLoader(items map[string]string) *countingLoader {
	return &countingLoader{calls: map[string]int{}, items: items}
}

func (l *countingLoader) Load(_ context.Context, name string) (secret.Credential, error) {
	l.mu.Lock()
	l.calls[name]++
	l.mu.Unlock()
	if l.err != nil {
		return secret.Credential{}, l.err
	}
	val, ok := l.items[name]
	if !ok {
		return secret.Credential{}, secret.ErrNotFound
	}
	return secret.NewCredential(name, []byte(val)), nil
}

func (l *countingLoader) callCount(item string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.calls[item]
}

const awsGroupUnitConfig = `version: 1
server:
  tls_cert: secret:sag-tls-cert
  tls_key: secret:sag-tls-key
storage:
  aws:
    region: us-east-1
    credentials: secret:sag-aws-cred
  groups:
    team:
      backend: aws-sm
      item: sag/groups/team
resources:
  orders:
    kind: daemon-fake
    connection: aws-sm:sag/groups/team#orders.conn
    agents: [skeleton]
  users:
    kind: daemon-fake
    connection: aws-sm:sag/groups/team#users.conn
    agents: [skeleton]
`

const awsGroupMixedConfig = `version: 1
server:
  tls_cert: secret:sag-tls-cert
  tls_key: secret:sag-tls-key
storage:
  aws:
    region: us-east-1
    credentials: secret:sag-aws-cred
  groups:
    team:
      backend: aws-sm
      item: sag/groups/team
resources:
  orders:
    kind: daemon-fake
    connection: aws-sm:sag/groups/team#orders.conn
    agents: [skeleton]
  users:
    kind: daemon-fake
    connection: aws-sm:sag/groups/team#users.conn
    agents: [skeleton]
  dedicated:
    kind: daemon-fake
    connection: aws-sm:sag/dedicated/conn
    agents: [skeleton]
`

func groupCreds() map[string]secret.Credential {
	return map[string]secret.Credential{
		"sag-aws-cred": secret.NewCredential("sag-aws-cred", []byte("cred-val-9x3b")),
	}
}

func TestGroupItemLoadedOncePerBatch(t *testing.T) {
	resetFake(t)
	cfg, err := config.Parse([]byte(awsGroupUnitConfig))
	if err != nil {
		t.Fatal(err)
	}

	groupJSON := `{"orders.conn":"dsn-orders-7x2q","users.conn":"dsn-users-4p1k"}`
	loader := newCountingLoader(map[string]string{"sag/groups/team": groupJSON})
	s := scrub.New(nil)
	inv := inventory.New()
	sched := &fakeScheduler{}

	_, err = openResources(context.Background(), noopLog(), cfg, groupCreds(), loader, s, inv, fakeApprovals{}, nil, sched, nil)
	if err != nil {
		t.Fatalf("openResources: %v", err)
	}

	if len(sched.unopened) != 2 {
		t.Fatalf("want 2 immediate openers, got %d", len(sched.unopened))
	}

	var wg sync.WaitGroup
	for i := range sched.unopened {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			_, _ = sched.unopened[idx].open(context.Background())
		}(i)
	}
	wg.Wait()

	calls := loader.callCount("sag/groups/team")
	if calls != 1 {
		t.Errorf("GetSecretValue called %d times, want 1", calls)
	}

	if s.String("dsn-orders-7x2q") == "dsn-orders-7x2q" {
		t.Error("orders DSN not registered with scrubber")
	}
	if s.String("dsn-users-4p1k") == "dsn-users-4p1k" {
		t.Error("users DSN not registered with scrubber")
	}
}

func TestUnreachableGroupMakesResourcesUnavailable(t *testing.T) {
	resetFake(t)
	cfg, err := config.Parse([]byte(awsGroupMixedConfig))
	if err != nil {
		t.Fatal(err)
	}

	var loadCount int64
	loader := &toggleLoader{
		items:            map[string]string{"sag/dedicated/conn": "dsn-dedicated-3m2k"},
		unavailableItems: map[string]bool{"sag/groups/team": true},
		calls:            &loadCount,
	}
	s := scrub.New(nil)
	inv := inventory.New()
	sched := &fakeScheduler{}

	_, err = openResources(context.Background(), noopLog(), cfg, groupCreds(), loader, s, inv, fakeApprovals{}, nil, sched, nil)
	if err != nil {
		t.Fatalf("openResources: %v", err)
	}

	if len(sched.unopened) != 3 {
		t.Fatalf("want 3 openers, got %d", len(sched.unopened))
	}

	ordersIdx, usersIdx, dedicatedIdx := -1, -1, -1
	for i, u := range sched.unopened {
		switch u.name {
		case "orders":
			ordersIdx = i
		case "users":
			usersIdx = i
		case "dedicated":
			dedicatedIdx = i
		}
	}
	if ordersIdx < 0 || usersIdx < 0 || dedicatedIdx < 0 {
		t.Fatalf("missing openers: orders=%d users=%d dedicated=%d", ordersIdx, usersIdx, dedicatedIdx)
	}

	_, ordersErr := sched.unopened[ordersIdx].open(context.Background())
	if ordersErr == nil {
		t.Error("orders open should fail when group item unreachable")
	}

	_, usersErr := sched.unopened[usersIdx].open(context.Background())
	if usersErr == nil {
		t.Error("users open should fail when group item unreachable")
	}

	_, dedicatedErr := sched.unopened[dedicatedIdx].open(context.Background())
	if dedicatedErr != nil {
		t.Errorf("dedicated open should succeed: %v", dedicatedErr)
	}

	loader.mu.Lock()
	loader.unavailableItems = map[string]bool{}
	loader.items["sag/groups/team"] = `{"orders.conn":"dsn-orders-retry","users.conn":"dsn-users-retry"}`
	loader.mu.Unlock()

	_, ordersRetryErr := sched.unopened[ordersIdx].open(context.Background())
	if ordersRetryErr != nil {
		t.Errorf("orders retry open should succeed: %v", ordersRetryErr)
	}

	_, usersRetryErr := sched.unopened[usersIdx].open(context.Background())
	if usersRetryErr != nil {
		t.Errorf("users retry open should succeed: %v", usersRetryErr)
	}
}

type toggleLoader struct {
	mu               sync.Mutex
	items            map[string]string
	unavailableItems map[string]bool
	calls            *int64
}

func (l *toggleLoader) Load(_ context.Context, name string) (secret.Credential, error) {
	l.mu.Lock()
	if l.calls != nil {
		*l.calls++
	}
	unavail := l.unavailableItems[name]
	val, ok := l.items[name]
	l.mu.Unlock()
	if unavail {
		return secret.Credential{}, secret.ErrUnavailable
	}
	if !ok {
		return secret.Credential{}, secret.ErrNotFound
	}
	return secret.NewCredential(name, []byte(val)), nil
}

func TestInvalidGroupJSONMakesResourcesUnavailable(t *testing.T) {
	resetFake(t)
	cfg, err := config.Parse([]byte(awsGroupUnitConfig))
	if err != nil {
		t.Fatal(err)
	}

	loader := newCountingLoader(map[string]string{"sag/groups/team": "not-json"})
	log, h := newTestLogger()
	inv := inventory.New()
	sched := &fakeScheduler{}

	_, err = openResources(context.Background(), log, cfg, groupCreds(), loader, scrub.New(nil), inv, fakeApprovals{}, nil, sched, nil)
	if err != nil {
		t.Fatalf("openResources: %v", err)
	}

	for _, u := range sched.unopened {
		_, _ = u.open(context.Background())
	}

	found := false
	for _, r := range h.records {
		if r.level == slog.LevelError && strings.Contains(r.msg, "invalid JSON") {
			found = true
			if strings.Contains(fmt.Sprint(r.attrs), "not-json") || strings.Contains(r.msg, "not-json") {
				t.Error("log message must not contain the invalid value")
			}
		}
	}
	if !found {
		t.Error("expected error log containing 'invalid JSON'")
	}
}

func TestGroupValueScrubbed(t *testing.T) {
	resetFake(t)
	cfg, err := config.Parse([]byte(awsGroupUnitConfig))
	if err != nil {
		t.Fatal(err)
	}

	groupJSON := `{"orders.conn":"postgres://u:pgpass-5q8m@host/db","users.conn":"postgres://u:pgpass-9k3r@host/db"}`
	loader := newCountingLoader(map[string]string{"sag/groups/team": groupJSON})
	s := scrub.New(nil)
	inv := inventory.New()
	sched := &fakeScheduler{}

	_, err = openResources(context.Background(), noopLog(), cfg, groupCreds(), loader, s, inv, fakeApprovals{}, nil, sched, nil)
	if err != nil {
		t.Fatalf("openResources: %v", err)
	}
	for i := range sched.unopened {
		_, _ = sched.unopened[i].open(context.Background())
	}

	if strings.Contains(s.String("pgpass-5q8m"), "pgpass-5q8m") {
		t.Error("orders password must be scrubbed from log line")
	}
	if strings.Contains(s.String("pgpass-9k3r"), "pgpass-9k3r") {
		t.Error("users password must be scrubbed from log line")
	}
}

func TestAbsentKeyMakesResourceUnavailable(t *testing.T) {
	resetFake(t)

	const cfgText = `version: 1
server:
  tls_cert: secret:sag-tls-cert
  tls_key: secret:sag-tls-key
storage:
  aws:
    region: us-east-1
    credentials: secret:sag-aws-cred
  groups:
    team:
      backend: aws-sm
      item: sag/groups/team
resources:
  orders:
    kind: daemon-fake
    connection: aws-sm:sag/groups/team#orders.conn
    agents: [skeleton]
  dedicated:
    kind: daemon-fake
    connection: aws-sm:sag/dedicated/conn
    agents: [skeleton]
`
	cfg, err := config.Parse([]byte(cfgText))
	if err != nil {
		t.Fatal(err)
	}

	groupJSON := `{"users.conn":"dsn-users"}`
	loader := newCountingLoader(map[string]string{
		"sag/groups/team":    groupJSON,
		"sag/dedicated/conn": "dsn-dedicated-5q9x",
	})
	log, h := newTestLogger()
	inv := inventory.New()
	sched := &fakeScheduler{}

	_, err = openResources(context.Background(), log, cfg, groupCreds(), loader, scrub.New(nil), inv, fakeApprovals{}, nil, sched, nil)
	if err != nil {
		t.Fatalf("openResources: %v", err)
	}

	ordersIdx, dedicatedIdx := -1, -1
	for i, u := range sched.unopened {
		if u.name == "orders" {
			ordersIdx = i
		}
		if u.name == "dedicated" {
			dedicatedIdx = i
		}
	}

	if ordersIdx >= 0 {
		_, openErr := sched.unopened[ordersIdx].open(context.Background())
		if !errors.Is(openErr, secret.ErrNotFound) {
			t.Errorf("orders open with absent key: got %v, want ErrNotFound", openErr)
		}
	}

	if dedicatedIdx >= 0 {
		_, openErr := sched.unopened[dedicatedIdx].open(context.Background())
		if openErr != nil {
			t.Errorf("dedicated should open successfully: %v", openErr)
		}
	}

	found := false
	for _, r := range h.records {
		if r.level == slog.LevelWarn && strings.Contains(r.msg, "group key missing") {
			found = true
		}
	}
	if !found {
		t.Error("expected warn log 'group key missing'")
	}
}
