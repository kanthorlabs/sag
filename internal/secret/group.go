package secret

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"time"
)

const (
	groupMaxBytes  = 65536
	groupMaxTries  = 5
	groupBaseDelay = 100 * time.Millisecond
	groupMaxDelay  = 2 * time.Second
)

type GroupEditor struct {
	Storage GroupStorage
	Group   string
	Sleep   func(time.Duration)
	RandN   func(int64) int64
}

func NewGroupEditor(storage GroupStorage, group string) *GroupEditor {
	return &GroupEditor{
		Storage: storage,
		Group:   group,
		Sleep:   time.Sleep,
		RandN:   func(n int64) int64 { return rand.Int63n(n) },
	}
}

func (e *GroupEditor) AddKey(ctx context.Context, item, key string, value Credential) error {
	labels := map[string]string{"sag.group": e.Group}
	if err := e.Storage.InitGroup(ctx, item, labels); err != nil {
		return err
	}
	return e.cas(ctx, item, func(m map[string]json.RawMessage) error {
		if _, exists := m[key]; exists {
			return ErrExists
		}
		raw, err := json.Marshal(string(value.Reveal()))
		if err != nil {
			return err
		}
		m[key] = json.RawMessage(raw)
		return nil
	})
}

func (e *GroupEditor) RemoveKey(ctx context.Context, item, key string) error {
	return e.cas(ctx, item, func(m map[string]json.RawMessage) error {
		if _, exists := m[key]; !exists {
			return errNoWrite
		}
		delete(m, key)
		return nil
	})
}

var errNoWrite = errors.New("no write needed")

func (e *GroupEditor) cas(ctx context.Context, item string, mutate func(map[string]json.RawMessage) error) error {
	labels := map[string]string{"sag.group": e.Group}
	var lastConflict error
	for attempt := 0; attempt < groupMaxTries; attempt++ {
		if attempt > 0 {
			d := backoff(attempt)
			half := d / 2
			jitter := time.Duration(e.RandN(int64(half + 1)))
			e.Sleep(half + jitter)
		}

		blob, token, err := e.Storage.ReadGroup(ctx, item)
		if err != nil {
			return err
		}

		m, err := decodeGroup(item, blob)
		if err != nil {
			return err
		}

		mutErr := mutate(m)
		if errors.Is(mutErr, errNoWrite) {
			zeroBlob(blob)
			return nil
		}
		if mutErr != nil {
			zeroBlob(blob)
			return mutErr
		}

		encoded, err := encodeGroup(e.Group, m)
		zeroBlob(blob)
		if err != nil {
			return err
		}

		writeErr := e.Storage.WriteGroup(ctx, item, token, encoded, labels)
		zeroBlob(encoded)
		if writeErr == nil {
			return nil
		}
		if errors.Is(writeErr, ErrConflict) {
			lastConflict = writeErr
			continue
		}
		return writeErr
	}
	_ = lastConflict
	return fmt.Errorf("group %s: concurrent update; try again", e.Group)
}

func decodeGroup(item string, blob []byte) (map[string]json.RawMessage, error) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(blob, &m); err != nil {
		return nil, fmt.Errorf("group item %s: invalid JSON", item)
	}
	for _, v := range m {
		if len(v) == 0 || v[0] != '"' {
			return nil, fmt.Errorf("group item %s: invalid JSON", item)
		}
	}
	if m == nil {
		m = map[string]json.RawMessage{}
	}
	return m, nil
}

func encodeGroup(group string, m map[string]json.RawMessage) ([]byte, error) {
	encoded, err := json.Marshal(m)
	if err != nil {
		return nil, err
	}
	if len(encoded) > groupMaxBytes {
		return nil, fmt.Errorf("group %s would exceed 64 KiB; use a dedicated secret or split the group", group)
	}
	return encoded, nil
}

func zeroBlob(b []byte) {
	for i := range b {
		b[i] = 0
	}
}

func backoff(attempt int) time.Duration {
	d := groupBaseDelay
	for i := 1; i < attempt; i++ {
		d *= 2
		if d > groupMaxDelay {
			d = groupMaxDelay
			break
		}
	}
	return d
}
