package daemon

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"

	"github.com/kanthorlabs/sag/internal/config"
	"github.com/kanthorlabs/sag/internal/secret"
)

func decodeGroupItems(ctx context.Context, log *slog.Logger, cfg *config.Config, creds map[string]secret.Credential) {
	type groupRef struct {
		item string
		key  string
	}
	type resourceGroupRef struct {
		resource string
		item     string
		key      string
	}

	var refs []resourceGroupRef
	for resName, r := range cfg.Resources {
		ref := string(r.Connection)
		if strings.HasPrefix(ref, "aws-sm:") {
			continue
		}
		item, key, ok := strings.Cut(ref, "#")
		if !ok {
			continue
		}
		refs = append(refs, resourceGroupRef{resource: resName, item: item, key: key})
	}

	decoded := map[string]map[string]string{}
	failed := map[string]bool{}
	for _, ref := range refs {
		if _, done := decoded[ref.item]; done {
			continue
		}
		if failed[ref.item] {
			continue
		}
		blob := creds[ref.item].Reveal()
		var m map[string]string
		if err := json.Unmarshal(blob, &m); err != nil {
			log.Error("group item "+ref.item+": invalid JSON", "error", err.Error())
			failed[ref.item] = true
			for i := range blob {
				blob[i] = 0
			}
			delete(creds, ref.item)
			continue
		}
		for i := range blob {
			blob[i] = 0
		}
		delete(creds, ref.item)
		decoded[ref.item] = m
	}

	for _, ref := range refs {
		m := decoded[ref.item]
		if m == nil {
			continue
		}
		val, ok := m[ref.key]
		if !ok {
			log.Warn("group key missing", "resource", ref.resource, "group_item", ref.item, "group_key", ref.key)
			continue
		}
		credKey := ref.item + "#" + ref.key
		creds[credKey] = secret.NewCredential(credKey, []byte(val))
		log.Info("group load", "resource", ref.resource, "group_item", ref.item, "group_key", ref.key)
	}
}
