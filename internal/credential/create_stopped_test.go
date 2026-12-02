package credential

import (
	"context"
	"testing"

	"github.com/kanthorlabs/sag/internal/instance"
)

func TestCreateContainerStoppedMessageDefault(t *testing.T) {
	opts := baseOpts(t)
	opts.ContainerRun = func(context.Context) (bool, error) { return false, nil }
	err := Create(context.Background(), opts)
	if err == nil {
		t.Fatal("want error; got nil")
	}
	if err.Error() != "container sag stopped; run sag service start" {
		t.Errorf("error = %q; want default message", err.Error())
	}
}

func TestCreateContainerStoppedMessageNonDefault(t *testing.T) {
	opts := baseOpts(t)
	opts.Instance = instance.Names{Name: "sag-e2e", Port: 8444}
	opts.ContainerRun = func(context.Context) (bool, error) { return false, nil }
	err := Create(context.Background(), opts)
	if err == nil {
		t.Fatal("want error; got nil")
	}
	if err.Error() != "container sag-e2e stopped; run sag service start" {
		t.Errorf("error = %q; want sag-e2e message", err.Error())
	}
}
