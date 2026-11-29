package credential

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	_ "github.com/kanthorlabs/sag/internal/dep/awsssm"
	"github.com/kanthorlabs/sag/internal/secret"
)

const yamlWithBastion = `version: 1
server:
  tls_cert: secret:sag-tls-cert
  tls_key: secret:sag-tls-key
dependencies:
  bastion:
    kind: aws-ssm
    target: i-0abc123
    region: us-east-1
    profile: test
resources: {}
`

const yamlBastionWithResources = `version: 1
server:
  tls_cert: secret:sag-tls-cert
  tls_key: secret:sag-tls-key
dependencies:
  bastion:
    kind: aws-ssm
    target: i-0abc123
    region: us-east-1
    profile: test
resources:
  res-a:
    kind: fakedb
    connection: secret:sag-res-res-a.conn
    agents: [agent-a]
    via: [bastion]
  res-b:
    kind: fakedb
    connection: secret:sag-res-res-b.conn
    agents: [agent-b]
    via: [bastion]
`

func TestCreateDepViaUnknownDep(t *testing.T) {
	opts := baseOpts(t)
	writeSAGYAML(t, opts.CfgDir, baseYAML)
	opts.Via = "bastion"
	err := Create(context.Background(), opts)
	want := "dependency bastion: not found"
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("want error containing %q; got %v", want, err)
	}
}

func TestCreateDepViaWritesYAML(t *testing.T) {
	opts := baseOpts(t)
	writeSAGYAML(t, opts.CfgDir, yamlWithBastion)
	opts.Via = "bastion"
	opts.StdinReader = strings.NewReader("fake-cred\n")
	if err := Create(context.Background(), opts); err != nil {
		t.Fatalf("Create with --via: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(opts.CfgDir, "sag.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	if !strings.Contains(text, "via:") || !strings.Contains(text, "bastion") {
		t.Fatalf("sag.yaml missing via field after create --via; got:\n%s", text)
	}
}

func TestDepCredentialCreateRefusal(t *testing.T) {
	dir := t.TempDir()
	writeSAGYAML(t, dir, yamlBastionWithResources)
	before, _ := os.ReadFile(filepath.Join(dir, "sag.yaml"))

	ds := &deleteStorage{metas: make(map[string]secret.Metadata)}
	opts := DeleteDepOptions{
		CfgDir:  dir,
		Backend: ds,
		Out:     io.Discard,
		Err:     io.Discard,
	}

	wantMsg := "dependency bastion: in use by resource res-a, res-b; delete those resources first"
	err := DeleteDependency(context.Background(), "bastion", nil, opts)
	if err == nil || err.Error() != wantMsg {
		t.Fatalf("want error %q; got %v", wantMsg, err)
	}

	after, _ := os.ReadFile(filepath.Join(dir, "sag.yaml"))
	if string(before) != string(after) {
		t.Errorf("sag.yaml changed despite refusal")
	}

	depSecret := "sag-dep-bastion.sso"
	for _, name := range ds.deleted {
		if name == depSecret {
			t.Errorf("dep secret %q was deleted despite refusal", depSecret)
		}
	}
}

func TestDepSecretRemovedAfterResourcesDeleted(t *testing.T) {
	dir := t.TempDir()
	writeSAGYAML(t, dir, yamlWithBastion)

	ds := &deleteStorage{metas: make(map[string]secret.Metadata)}
	opts := DeleteDepOptions{
		CfgDir:  dir,
		Backend: ds,
		Out:     io.Discard,
		Err:     io.Discard,
	}

	tty := writeTTY(t, "bastion\n")

	err := DeleteDependency(context.Background(), "bastion", tty, opts)
	if err != nil {
		t.Fatalf("DeleteDependency after resources removed: %v", err)
	}

	depSecret := "sag-dep-bastion.sso"
	found := false
	for _, name := range ds.deleted {
		if name == depSecret {
			found = true
		}
	}
	if !found {
		t.Errorf("dep secret %q not deleted after successful DeleteDependency; deleted=%v", depSecret, ds.deleted)
	}
}
