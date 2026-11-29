package daemon

import (
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/kanthorlabs/sag/internal/config"
	"github.com/kanthorlabs/sag/internal/secret"
)

type logRecord struct {
	level slog.Level
	msg   string
	attrs map[string]string
}

type recordingHandler struct {
	records []logRecord
}

func (h *recordingHandler) Enabled(_ context.Context, l slog.Level) bool { return true }

func (h *recordingHandler) Handle(_ context.Context, r slog.Record) error {
	rec := logRecord{level: r.Level, msg: r.Message, attrs: map[string]string{}}
	r.Attrs(func(a slog.Attr) bool {
		rec.attrs[a.Key] = a.Value.String()
		return true
	})
	h.records = append(h.records, rec)
	return nil
}

func (h *recordingHandler) WithAttrs(attrs []slog.Attr) slog.Handler { return h }
func (h *recordingHandler) WithGroup(name string) slog.Handler       { return h }

func newTestLogger() (*slog.Logger, *recordingHandler) {
	h := &recordingHandler{}
	return slog.New(h), h
}

func TestSGAC15_DaemonGroupDecode(t *testing.T) {
	t.Run("two resources one group plus dedicated", func(t *testing.T) {
		cfg := &config.Config{
			Resources: map[string]config.Resource{
				"orders":    {Kind: "postgres", Connection: config.SecretRef("sag-test-sg-g1#orders.conn")},
				"users":     {Kind: "postgres", Connection: config.SecretRef("sag-test-sg-g1#users.conn")},
				"dedicated": {Kind: "postgres", Connection: config.SecretRef("sag-res-dedicated.conn")},
			},
		}
		groupJSON := `{"orders.conn":"v-orders","users.conn":"v-users"}`
		creds := map[string]secret.Credential{
			"sag-test-sg-g1":         secret.NewCredential("sag-test-sg-g1", []byte(groupJSON)),
			"sag-res-dedicated.conn": secret.NewCredential("sag-res-dedicated.conn", []byte("v-dedicated")),
		}
		log, _ := newTestLogger()
		decodeGroupItems(context.Background(), log, cfg, creds)

		if _, ok := creds["sag-test-sg-g1#orders.conn"]; !ok {
			t.Error("creds missing sag-test-sg-g1#orders.conn")
		}
		if _, ok := creds["sag-test-sg-g1#users.conn"]; !ok {
			t.Error("creds missing sag-test-sg-g1#users.conn")
		}
		if _, ok := creds["sag-res-dedicated.conn"]; !ok {
			t.Error("dedicated credential was removed")
		}
	})

	t.Run("absent key logs warn", func(t *testing.T) {
		cfg := &config.Config{
			Resources: map[string]config.Resource{
				"absent": {Kind: "postgres", Connection: config.SecretRef("sag-test-sg-g2#absent.conn")},
			},
		}
		creds := map[string]secret.Credential{
			"sag-test-sg-g2": secret.NewCredential("sag-test-sg-g2", []byte(`{}`)),
		}
		log, h := newTestLogger()
		decodeGroupItems(context.Background(), log, cfg, creds)

		if _, ok := creds["sag-test-sg-g2#absent.conn"]; ok {
			t.Error("absent key should not be in creds")
		}
		found := false
		for _, r := range h.records {
			if r.level == slog.LevelWarn && strings.Contains(r.msg, "group key missing") {
				found = true
			}
		}
		if !found {
			t.Error("expected Warn log containing 'group key missing'")
		}
	})

	t.Run("invalid JSON logs error", func(t *testing.T) {
		cfg := &config.Config{
			Resources: map[string]config.Resource{
				"bad": {Kind: "postgres", Connection: config.SecretRef("sag-test-sg-g3#bad.conn")},
			},
		}
		creds := map[string]secret.Credential{
			"sag-test-sg-g3": secret.NewCredential("sag-test-sg-g3", []byte("not-json")),
		}
		log, h := newTestLogger()
		decodeGroupItems(context.Background(), log, cfg, creds)

		if _, ok := creds["sag-test-sg-g3#bad.conn"]; ok {
			t.Error("bad key should not be in creds after invalid JSON")
		}
		found := false
		for _, r := range h.records {
			if r.level == slog.LevelError && strings.Contains(r.msg, "invalid JSON") {
				found = true
			}
		}
		if !found {
			t.Error("expected Error log containing 'invalid JSON'")
		}
	})

	t.Run("item removed from creds after decode", func(t *testing.T) {
		cfg := &config.Config{
			Resources: map[string]config.Resource{
				"orders": {Kind: "postgres", Connection: config.SecretRef("sag-test-sg-g1#orders.conn")},
			},
		}
		groupJSON := `{"orders.conn":"v-orders"}`
		creds := map[string]secret.Credential{
			"sag-test-sg-g1": secret.NewCredential("sag-test-sg-g1", []byte(groupJSON)),
		}
		log, _ := newTestLogger()
		decodeGroupItems(context.Background(), log, cfg, creds)

		if _, ok := creds["sag-test-sg-g1"]; ok {
			t.Error("group item still in creds map after decode")
		}
	})

	t.Run("item bytes zeroed after decode", func(t *testing.T) {
		cfg := &config.Config{
			Resources: map[string]config.Resource{
				"orders": {Kind: "postgres", Connection: config.SecretRef("sag-test-sg-g5#orders.conn")},
			},
		}
		groupJSON := `{"orders.conn":"v-orders"}`
		creds := map[string]secret.Credential{
			"sag-test-sg-g5": secret.NewCredential("sag-test-sg-g5", []byte(groupJSON)),
		}
		blob := creds["sag-test-sg-g5"].Reveal()
		blobRef := blob
		log, _ := newTestLogger()
		decodeGroupItems(context.Background(), log, cfg, creds)

		for i, b := range blobRef {
			if b != 0 {
				t.Errorf("byte %d not zeroed: %d", i, b)
			}
		}
	})

	t.Run("absent item fails not extracted", func(t *testing.T) {
		cfg := &config.Config{
			Resources: map[string]config.Resource{
				"orders": {Kind: "postgres", Connection: config.SecretRef("sag-test-sg-g6#orders.conn")},
			},
		}
		creds := map[string]secret.Credential{}
		log, _ := newTestLogger()
		decodeGroupItems(context.Background(), log, cfg, creds)

		if _, ok := creds["sag-test-sg-g6#orders.conn"]; ok {
			t.Error("absent item should not produce a grouped cred")
		}
	})

	t.Run("item decoded once for two resources", func(t *testing.T) {
		cfg := &config.Config{
			Resources: map[string]config.Resource{
				"r1": {Kind: "postgres", Connection: config.SecretRef("sag-test-sg-g4#r1.conn")},
				"r2": {Kind: "postgres", Connection: config.SecretRef("sag-test-sg-g4#r2.conn")},
			},
		}
		calls := 0
		groupVal := `{"r1.conn":"v1","r2.conn":"v2"}`
		creds := map[string]secret.Credential{
			"sag-test-sg-g4": secret.NewCredential("sag-test-sg-g4", []byte(groupVal)),
		}
		log, h := newTestLogger()
		decodeGroupItems(context.Background(), log, cfg, creds)
		_ = calls
		infoCount := 0
		for _, r := range h.records {
			if r.level == slog.LevelInfo && r.msg == "group load" {
				infoCount++
			}
		}
		if infoCount != 2 {
			t.Errorf("expected 2 'group load' info logs (one per key), got %d", infoCount)
		}
		if _, ok := creds["sag-test-sg-g4#r1.conn"]; !ok {
			t.Error("missing cred for r1.conn")
		}
		if _, ok := creds["sag-test-sg-g4#r2.conn"]; !ok {
			t.Error("missing cred for r2.conn")
		}
	})

	t.Run("item removed from creds after decode", func(t *testing.T) {
		cfg := &config.Config{
			Resources: map[string]config.Resource{
				"orders": {Kind: "postgres", Connection: config.SecretRef("sag-test-sg-g5#orders.conn")},
			},
		}
		creds := map[string]secret.Credential{
			"sag-test-sg-g5": secret.NewCredential("sag-test-sg-g5", []byte(`{"orders.conn":"v"}`)),
		}
		log, _ := newTestLogger()
		decodeGroupItems(context.Background(), log, cfg, creds)
		if _, ok := creds["sag-test-sg-g5"]; ok {
			t.Error("group item still in creds map after decode")
		}
	})

	t.Run("item bytes zeroed after decode", func(t *testing.T) {
		cfg := &config.Config{
			Resources: map[string]config.Resource{
				"orders": {Kind: "postgres", Connection: config.SecretRef("sag-test-sg-g6#orders.conn")},
			},
		}
		cred := secret.NewCredential("sag-test-sg-g6", []byte(`{"orders.conn":"v"}`))
		blob := cred.Reveal()
		creds := map[string]secret.Credential{
			"sag-test-sg-g6": cred,
		}
		log, _ := newTestLogger()
		decodeGroupItems(context.Background(), log, cfg, creds)
		for i, b := range blob {
			if b != 0 {
				t.Errorf("byte %d not zeroed after decode: got %d", i, b)
				break
			}
		}
	})
}

func TestSGAC15_ScrubbingAfterDecode(t *testing.T) {
	password := "hunter2secret"
	dsn := "postgres://user:" + password + "@localhost/orders"
	cfg := &config.Config{
		Resources: map[string]config.Resource{
			"orders": {Kind: "postgres", Connection: config.SecretRef("sag-test-sg-g9#orders.conn")},
		},
	}
	groupJSON := `{"orders.conn":"` + dsn + `"}`
	creds := map[string]secret.Credential{
		"sag-test-sg-g9": secret.NewCredential("sag-test-sg-g9", []byte(groupJSON)),
	}
	log, _ := newTestLogger()
	decodeGroupItems(context.Background(), log, cfg, creds)
	sc := newScrubber(cfg, creds)

	line := "connecting to " + dsn
	scrubbed := sc.String(line)
	if strings.Contains(scrubbed, password) {
		t.Errorf("scrubber.String still contains password in scrubbed output")
	}
	if strings.Contains(scrubbed, dsn) {
		t.Errorf("scrubber.String still contains full DSN in scrubbed output")
	}
}
