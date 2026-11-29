package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/kanthorlabs/sag/internal/scrub"
	"github.com/kanthorlabs/sag/internal/secret"
)

const groupCacheTTL = 30 * time.Second

type groupCacheEntry struct {
	keys   map[string]string
	expiry time.Time
}

type groupLoad struct {
	done chan struct{}
	keys map[string]string
	err  error
}

type awsGroupCache struct {
	mu      sync.Mutex
	items   map[string]groupCacheEntry
	pending map[string]*groupLoad
	now     func() time.Time
}

func newAWSGroupCache() *awsGroupCache {
	return &awsGroupCache{
		items:   map[string]groupCacheEntry{},
		pending: map[string]*groupLoad{},
		now:     time.Now,
	}
}

func (c *awsGroupCache) loadItem(ctx context.Context, loader AWSLoader, item string) (map[string]string, error) {
	c.mu.Lock()
	if entry, hit := c.items[item]; hit && c.now().Before(entry.expiry) {
		keys := entry.keys
		c.mu.Unlock()
		return keys, nil
	}
	if p, ok := c.pending[item]; ok {
		c.mu.Unlock()
		select {
		case <-p.done:
			return p.keys, p.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	p := &groupLoad{done: make(chan struct{})}
	c.pending[item] = p
	c.mu.Unlock()

	keys, err := c.fetch(ctx, loader, item)
	p.keys = keys
	p.err = err
	close(p.done)

	c.mu.Lock()
	delete(c.pending, item)
	if err == nil {
		c.items[item] = groupCacheEntry{keys: keys, expiry: c.now().Add(groupCacheTTL)}
	}
	c.mu.Unlock()
	return keys, err
}

func (c *awsGroupCache) fetch(ctx context.Context, loader AWSLoader, item string) (map[string]string, error) {
	cred, err := loader.Load(ctx, item)
	if err != nil {
		return nil, err
	}
	raw := cred.Reveal()
	var m map[string]string
	parseErr := json.Unmarshal(raw, &m)
	for i := range raw {
		raw[i] = 0
	}
	if parseErr != nil {
		return nil, fmt.Errorf("group item %s: invalid JSON", item)
	}
	return m, nil
}

func (c *awsGroupCache) loadKey(ctx context.Context, log *slog.Logger, loader AWSLoader, scrubber scrub.Scrubber, resourceName, item, key string) (secret.Credential, error) {
	keys, err := c.loadItem(ctx, loader, item)
	if err != nil {
		if err.Error() == fmt.Sprintf("group item %s: invalid JSON", item) {
			log.Error(err.Error(), "resource", resourceName, "group_item", item, "group_key", key)
		}
		return secret.Credential{}, err
	}
	val, ok := keys[key]
	if !ok {
		log.Warn("group key missing", "resource", resourceName, "group_item", item, "group_key", key)
		return secret.Credential{}, secret.ErrNotFound
	}
	credKey := item + "#" + key
	cred := secret.NewCredential(credKey, []byte(val))
	scrubber.Add(cred)
	log.Info("group load", "resource", resourceName, "group_item", item, "group_key", key)
	return cred, nil
}

func isAWSGroupRef(ref string) (item, key string, ok bool) {
	bare := strings.TrimPrefix(ref, "aws-sm:")
	if bare == ref {
		return "", "", false
	}
	item, key, ok = strings.Cut(bare, "#")
	return item, key, ok
}

func LoadAWSGroupKey(ctx context.Context, loader AWSLoader, item, key string) (secret.Credential, error) {
	cred, err := loader.Load(ctx, item)
	if err != nil {
		return secret.Credential{}, err
	}
	raw := cred.Reveal()
	return ExtractGroupKey(raw, item, key)
}
