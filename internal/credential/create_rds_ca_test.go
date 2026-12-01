package credential

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/kanthorlabs/sag/internal/core"
	"github.com/kanthorlabs/sag/internal/instance"
	"github.com/kanthorlabs/sag/internal/rdsca"
	"github.com/kanthorlabs/sag/internal/secret"
)

const rdsTestHost = "mydb.abcdefghijkl.eu-west-1.rds.amazonaws.com"

type caCapture struct {
	pem    []byte
	called bool
}

func rdsCreateOpts(t *testing.T, host string, tls core.TLSMode, capture *caCapture, out *bytes.Buffer) CreateOptions {
	t.Helper()
	opts := baseOpts(t)
	writeSAGYAML(t, opts.CfgDir, baseYAML)
	opts.TLS = tls
	opts.KindLookup = func(k string) (core.CredentialKind, bool) {
		return fakeKind{notes: core.CredentialNotes{Host: host}}, k == "fakedb"
	}
	opts.CheckCred = func(_ context.Context, _ string, _ core.TLSMode, _ secret.Credential, caPem []byte, _ string) error {
		capture.called = true
		capture.pem = caPem
		return nil
	}
	opts.Out = out
	return opts
}

func TestDXAC54_AmazonRDSRootsAtCreate(t *testing.T) {
	t.Run("rds host gets region roots", createAddsRegionRootsForRDSHost)
	t.Run("explicit ca wins", createKeepsExplicitCAForRDSHost)
	t.Run("no roots outside verify-full or rds", createAddsNoRootsOutsideVerifyFullOrRDS)
}

func createAddsRegionRootsForRDSHost(t *testing.T) {
	var capture caCapture
	var out bytes.Buffer
	opts := rdsCreateOpts(t, rdsTestHost, core.TLSVerifyFull, &capture, &out)
	if err := Create(context.Background(), opts); err != nil {
		t.Fatalf("Create: %v", err)
	}
	want, _ := rdsca.RootsForRegion("eu-west-1", time.Now())
	if !bytes.Equal(capture.pem, want) {
		t.Fatal("check did not get the eu-west-1 RDS roots")
	}
	stored, err := opts.Storage.Load(context.Background(), secretCAName(instance.Default(), opts.Backend, opts.Name))
	if err != nil {
		t.Fatalf("CA secret not stored: %v", err)
	}
	if !bytes.Equal(stored.Reveal(), want) {
		t.Fatal("stored CA secret differs from the eu-west-1 RDS roots")
	}
	if !strings.Contains(out.String(), "ok tls-ca amazon-rds eu-west-1\n") {
		t.Fatalf("output %q has no tls-ca line", out.String())
	}
}

func createKeepsExplicitCAForRDSHost(t *testing.T) {
	explicit, _ := rdsca.RootsForRegion("us-east-1", time.Now())
	var capture caCapture
	var out bytes.Buffer
	opts := rdsCreateOpts(t, rdsTestHost, core.TLSVerifyFull, &capture, &out)
	opts.TLSCAPem = explicit
	if err := Create(context.Background(), opts); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if !bytes.Equal(capture.pem, explicit) {
		t.Fatal("check did not get the explicit CA")
	}
	if strings.Contains(out.String(), "tls-ca") {
		t.Fatalf("output %q has a tls-ca line for an explicit CA", out.String())
	}
}

func createAddsNoRootsOutsideVerifyFullOrRDS(t *testing.T) {
	cases := []struct {
		name string
		host string
		tls  core.TLSMode
	}{
		{"rds host with insecure-skip-verify", rdsTestHost, core.TLSInsecureSkipVerify},
		{"rds host with disable", rdsTestHost, core.TLSDisable},
		{"other host with verify-full", "db.example.com", core.TLSVerifyFull},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var capture caCapture
			var out bytes.Buffer
			opts := rdsCreateOpts(t, c.host, c.tls, &capture, &out)
			if err := Create(context.Background(), opts); err != nil {
				t.Fatalf("Create: %v", err)
			}
			if !capture.called || len(capture.pem) != 0 {
				t.Fatalf("check called = %v with %d CA bytes; want a call with none", capture.called, len(capture.pem))
			}
			if _, err := opts.Storage.Load(context.Background(), secretCAName(instance.Default(), opts.Backend, opts.Name)); err == nil {
				t.Fatal("CA secret stored; want none")
			}
		})
	}
}
