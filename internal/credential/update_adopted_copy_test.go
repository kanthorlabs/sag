package credential

import (
	"context"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/kanthorlabs/sag/internal/deploy"
	"github.com/kanthorlabs/sag/internal/secret"
)

func TestUpdateRenameCopiesAdoptedSecretWithOneShot(t *testing.T) {
	dir := t.TempDir()
	writeSAGYAML(t, dir, updateBaseYAML)

	ttyR, ttyW, _ := os.Pipe()
	_, _ = ttyW.WriteString("mydb-new\n")
	_ = ttyW.Close()

	opts := baseUpdateOpts(t, dir)
	opts.Backend = makeListStorage([]secret.Metadata{
		{Name: "sag-res-mydb.conn", Labels: map[string]string{
			"sag.resource": "mydb", "sag.kind": "fakedb", "sag.role": "connection",
		}, CreatedAt: time.Now()},
		{Name: "sag-res-mydb.extra", Labels: map[string]string{
			"sag.resource": "mydb", "sag.kind": "fakedb", "sag.role": "extra",
		}, CreatedAt: time.Now()},
	})
	opts.Image = "sag:test"
	opts.Rename = "mydb-new"
	opts.OpenTTY = func() (*os.File, error) { return ttyR, nil }
	cats := map[string][]string{}
	opts.PipeCopy = func(_ context.Context, cat []string, _ []string) error {
		cats[cat[len(cat)-1]] = cat
		return nil
	}

	if err := Update(context.Background(), opts); err != nil {
		t.Fatalf("Update: %v", err)
	}

	p := deploy.DefaultFlags.Product
	want := []string{"run", "--rm", "--network=none", "--read-only",
		"--secret", p.Secret("sag-res-mydb.extra", "sag-res-mydb.extra", ""),
		"sag:test", "secret", "cat", "sag-res-mydb.extra"}
	if got := cats["sag-res-mydb.extra"]; !reflect.DeepEqual(got, want) {
		t.Errorf("adopted secret cat args\ngot:  %v\nwant: %v", got, want)
	}
}
