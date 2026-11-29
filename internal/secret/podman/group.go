package podman

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"time"

	"github.com/kanthorlabs/sag/internal/secret"
)

type rawSecretWithValue struct {
	Spec struct {
		Name   string            `json:"Name"`
		Labels map[string]string `json:"Labels"`
	} `json:"Spec"`
	SecretData string    `json:"SecretData"`
	UpdatedAt  time.Time `json:"UpdatedAt"`
}

type GroupBackend struct {
	Backend
}

func NewGroup(runner secretRunner) *GroupBackend {
	return &GroupBackend{Backend: *New(runner)}
}

func (b *GroupBackend) ReadGroup(ctx context.Context, item string) ([]byte, string, error) {
	out, err := b.Backend.runner.Run(ctx, nil, "secret", "inspect", "--showsecret", item)
	if err != nil {
		if isNotFoundError(err) {
			return nil, "", secret.ErrNotFound
		}
		if isUnavailableError(err) {
			return nil, "", secret.ErrUnavailable
		}
		return nil, "", err
	}
	var infos []rawSecretWithValue
	if err := json.Unmarshal(out, &infos); err != nil || len(infos) == 0 {
		return nil, "", fmt.Errorf("group item %s: invalid JSON", item)
	}
	info := infos[0]
	token := info.UpdatedAt.Format(time.RFC3339Nano)
	return []byte(info.SecretData), token, nil
}

func (b *GroupBackend) WriteGroup(ctx context.Context, item, token string, blob []byte, labels map[string]string) error {
	info, err := b.Backend.runner.SecretInspect(ctx, item)
	if err != nil {
		if isNotFoundError(err) {
			return secret.ErrNotFound
		}
		return err
	}
	if info.UpdatedAt.Format(time.RFC3339Nano) != token {
		return secret.ErrConflict
	}
	keys := make([]string, 0, len(labels))
	for k := range labels {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	args := []string{"secret", "create", "--replace"}
	for _, k := range keys {
		args = append(args, "--label", k+"="+labels[k])
	}
	args = append(args, item, "-")
	_, werr := b.Backend.runner.Run(ctx, bytes.NewReader(blob), args...)
	if werr != nil {
		if isUnavailableError(werr) {
			return secret.ErrUnavailable
		}
		return werr
	}
	return nil
}

func (b *GroupBackend) InitGroup(ctx context.Context, item string, labels map[string]string) error {
	err := b.Backend.Put(ctx, item, secret.NewCredential(item, []byte("{}")), labels)
	if err == nil || err == secret.ErrExists {
		return nil
	}
	return err
}

var _ secret.GroupStorage = (*GroupBackend)(nil)
