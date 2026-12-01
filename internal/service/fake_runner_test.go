package service

import (
	"context"
	"io"
	"strings"
)

type fakeRunner struct {
	calls    []string
	outputs  map[string][]byte
	errors   map[string]error
	defaults []byte
}

func newFake() *fakeRunner {
	return &fakeRunner{
		outputs: make(map[string][]byte),
		errors:  make(map[string]error),
	}
}

func (f *fakeRunner) Run(_ context.Context, _ io.Reader, args ...string) ([]byte, error) {
	key := strings.Join(args, " ")
	f.calls = append(f.calls, key)
	if err, ok := f.errors[key]; ok {
		return nil, err
	}
	if out, ok := f.outputs[key]; ok {
		return out, nil
	}
	return f.defaults, nil
}

func (f *fakeRunner) called(substr string) bool {
	for _, c := range f.calls {
		if strings.Contains(c, substr) {
			return true
		}
	}
	return false
}
