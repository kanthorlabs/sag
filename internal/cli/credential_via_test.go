package cli

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kanthorlabs/sag/internal/core"
	"github.com/kanthorlabs/sag/internal/credential"
	"github.com/kanthorlabs/sag/internal/secret"
)

const viaTestSAGYAML = `version: 1
server:
  tls_cert: secret:sag-tls-cert
  tls_key: secret:sag-tls-key
dependencies:
  prod-bastion:
    kind: aws-ssm
    target: i-0abc
    region: us-east-1
    profile: p
`

func TestCredentialCreateViaPassedToCheckCred(t *testing.T) {
	cfgDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(cfgDir, "sag.yaml"), []byte(viaTestSAGYAML), 0o644); err != nil {
		t.Fatal(err)
	}

	std := IO{
		In:         strings.NewReader(""),
		Out:        io.Discard,
		Err:        io.Discard,
		IsTerminal: func(any) bool { return false },
		Mode:       ModeHost,
	}

	opts, ok := parseCredentialCreateFlags([]string{
		"mydb", "--kind", "postgres", "--via", "prod-bastion",
		"--tls", "disable", "--stdin", "--agent", "claude-code",
	}, std)
	if !ok {
		t.Fatal("parseCredentialCreateFlags returned false; --via flag not accepted")
	}

	var gotVia string
	opts.CheckCred = func(_ context.Context, _ string, _ core.TLSMode, _ secret.Credential, _ []byte, via string) error {
		gotVia = via
		return nil
	}
	opts.CfgDir = cfgDir
	opts.Storage = &fakeViaStorage{}
	opts.KindLookup = func(k string) (core.CredentialKind, bool) {
		a, ok := core.Lookup(k)
		if !ok {
			return nil, false
		}
		ck, ok := a.(core.CredentialKind)
		return ck, ok
	}
	opts.ContainerRun = func(_ context.Context) (bool, error) { return true, nil }
	opts.ServiceStart = func(_ context.Context, _ io.Writer) error { return nil }
	opts.OpenTTY = func() (*os.File, error) { return nil, nil }
	opts.StdinReader = strings.NewReader("postgres://user:pass@db:5432/mydb\n")
	opts.IsStdinTerm = false
	opts.Out = io.Discard
	opts.Err = io.Discard

	if err := credential.Create(context.Background(), opts); err != nil {
		t.Logf("credential.Create error (non-fatal): %v", err)
	}

	if gotVia != "prod-bastion" {
		t.Errorf("CheckCred received via = %q; want %q", gotVia, "prod-bastion")
	}
}

type fakeViaStorage struct{}

func (s *fakeViaStorage) Put(_ context.Context, _ string, _ secret.Credential, _ map[string]string) error {
	return nil
}

func (s *fakeViaStorage) Load(_ context.Context, name string) (secret.Credential, error) {
	return secret.Credential{}, secret.ErrNotFound
}

func (s *fakeViaStorage) Delete(_ context.Context, _ string) error {
	return nil
}

func (s *fakeViaStorage) Metadata(_ context.Context, _ string) (secret.Metadata, error) {
	return secret.Metadata{}, secret.ErrNotFound
}

func (s *fakeViaStorage) List(_ context.Context, _ map[string]string) ([]secret.Metadata, error) {
	return nil, nil
}
