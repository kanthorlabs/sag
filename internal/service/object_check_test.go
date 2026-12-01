package service

import (
	"context"
	"strings"
	"testing"

	"github.com/kanthorlabs/sag/internal/instance"
	"github.com/kanthorlabs/sag/internal/podman"
	"github.com/kanthorlabs/sag/internal/stepline"
)

func noopWriter() stepline.Writer {
	var sb strings.Builder
	return stepline.New(&sb)
}

func defaultNames() instance.Names {
	return instance.Default()
}

func namedNames(name string) instance.Names {
	return instance.Names{Name: name}
}

func notFoundErr() error {
	return &podman.RunError{Stderr: "no such container"}
}

func TestCheckContainerAbsent(t *testing.T) {
	r := newFake()
	r.defaults = []byte("other\n")
	r.errors["container inspect sag --format {{index .Config.Labels \"sag.instance\"}}"] = notFoundErr()
	if err := checkContainer(context.Background(), r, noopWriter(), defaultNames()); err != nil {
		t.Errorf("absent container: want nil, got %v", err)
	}
}

func TestCheckContainerUnlabeledDefault(t *testing.T) {
	r := newFake()
	r.defaults = []byte("other\n")
	r.outputs["container inspect sag --format {{index .Config.Labels \"sag.instance\"}}"] = []byte("\n")
	if err := checkContainer(context.Background(), r, noopWriter(), defaultNames()); err != nil {
		t.Errorf("unlabeled container + default instance: want nil, got %v", err)
	}
}

func TestCheckContainerUnlabeledNonDefault(t *testing.T) {
	r := newFake()
	r.outputs["container inspect prod --format {{index .Config.Labels \"sag.instance\"}}"] = []byte("\n")
	if err := checkContainer(context.Background(), r, noopWriter(), namedNames("prod")); err == nil {
		t.Error("unlabeled container + non-default instance: want error, got nil")
	}
}

func TestCheckContainerLabelMatchesInstance(t *testing.T) {
	r := newFake()
	r.outputs["container inspect prod --format {{index .Config.Labels \"sag.instance\"}}"] = []byte("prod\n")
	if err := checkContainer(context.Background(), r, noopWriter(), namedNames("prod")); err != nil {
		t.Errorf("label matches instance: want nil, got %v", err)
	}
}

func TestCheckContainerLabelDiffersFromInstance(t *testing.T) {
	r := newFake()
	r.outputs["container inspect prod --format {{index .Config.Labels \"sag.instance\"}}"] = []byte("other\n")
	if err := checkContainer(context.Background(), r, noopWriter(), namedNames("prod")); err == nil {
		t.Error("label differs from instance: want error, got nil")
	}
}

func TestCheckVolumeAbsent(t *testing.T) {
	r := newFake()
	r.defaults = []byte("other\n")
	r.errors["volume inspect sag-state --format {{index .Labels \"sag.instance\"}}"] = &podman.RunError{Stderr: "no such volume"}
	if err := checkVolume(context.Background(), r, noopWriter(), defaultNames()); err != nil {
		t.Errorf("absent volume: want nil, got %v", err)
	}
}

func TestCheckVolumeUnlabeledDefault(t *testing.T) {
	r := newFake()
	r.defaults = []byte("other\n")
	r.outputs["volume inspect sag-state --format {{index .Labels \"sag.instance\"}}"] = []byte("\n")
	if err := checkVolume(context.Background(), r, noopWriter(), defaultNames()); err != nil {
		t.Errorf("unlabeled volume + default instance: want nil, got %v", err)
	}
}

func TestCheckVolumeUnlabeledNonDefault(t *testing.T) {
	r := newFake()
	r.outputs["volume inspect prod-state --format {{index .Labels \"sag.instance\"}}"] = []byte("\n")
	if err := checkVolume(context.Background(), r, noopWriter(), namedNames("prod")); err == nil {
		t.Error("unlabeled volume + non-default instance: want error, got nil")
	}
}

func TestCheckVolumeLabelMatchesInstance(t *testing.T) {
	r := newFake()
	r.outputs["volume inspect prod-state --format {{index .Labels \"sag.instance\"}}"] = []byte("prod\n")
	if err := checkVolume(context.Background(), r, noopWriter(), namedNames("prod")); err != nil {
		t.Errorf("label matches instance: want nil, got %v", err)
	}
}

func TestCheckVolumeLabelDiffersFromInstance(t *testing.T) {
	r := newFake()
	r.outputs["volume inspect prod-state --format {{index .Labels \"sag.instance\"}}"] = []byte("other\n")
	if err := checkVolume(context.Background(), r, noopWriter(), namedNames("prod")); err == nil {
		t.Error("label differs from instance: want error, got nil")
	}
}
