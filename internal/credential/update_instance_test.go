package credential

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kanthorlabs/sag/internal/instance"
	"github.com/kanthorlabs/sag/internal/secret"
)

func TestUpdateRenameUsesInstanceNames(t *testing.T) {
	dir := t.TempDir()
	writeSAGYAML(t, dir, strings.ReplaceAll(updateBaseYAML, "secret:sag-res-mydb.conn", "secret:sag-e2e-res-mydb.conn"))

	ttyR, ttyW, _ := os.Pipe()
	_, _ = ttyW.WriteString("mydb-new\n")
	_ = ttyW.Close()

	e2e := instance.Default()
	e2e.Name = "sag-e2e"

	opts := baseUpdateOpts(t, dir)
	opts.Backend = makeListStorage([]secret.Metadata{
		{Name: "sag-e2e-res-mydb.conn", Labels: map[string]string{
			"sag.resource": "mydb", "sag.kind": "fakedb", "sag.role": "connection", "sag.instance": "sag-e2e",
		}, CreatedAt: time.Now()},
	})
	opts.Instance = e2e
	opts.Rename = "mydb-new"
	opts.OpenTTY = func() (*os.File, error) { return ttyR, nil }
	var catArgs, createArgs []string
	opts.PipeCopy = func(_ context.Context, cat []string, create []string) error {
		catArgs, createArgs = cat, create
		return nil
	}
	var execs [][]string
	opts.PodmanExec = func(_ context.Context, args ...string) error {
		execs = append(execs, args)
		return nil
	}

	if err := Update(context.Background(), opts); err != nil {
		t.Fatalf("Update: %v", err)
	}

	if len(catArgs) < 2 || catArgs[0] != "exec" || catArgs[1] != "sag-e2e" {
		t.Errorf("cat args = %v; want exec in container sag-e2e", catArgs)
	}
	if !slices.Contains(createArgs, "sag-e2e-res-mydb-new.conn") {
		t.Errorf("create args = %v; want new secret sag-e2e-res-mydb-new.conn", createArgs)
	}
	if !slices.Contains(createArgs, "sag.instance=sag-e2e") {
		t.Errorf("create args = %v; want label sag.instance=sag-e2e", createArgs)
	}
	for _, args := range execs {
		if len(args) > 1 && args[0] == "exec" && args[1] != "sag-e2e" {
			t.Errorf("podman exec into %q; want only container sag-e2e (args %v)", args[1], args)
		}
	}
	if len(execs) == 0 {
		t.Error("no podman exec call; want resource test in container sag-e2e")
	}
}
