package dxh_test

import (
	"slices"
	"testing"

	"github.com/kanthorlabs/sag/e2e/devx/dxh"
	"github.com/kanthorlabs/sag/internal/instance"
)

func TestProductInstanceIsNotDefaultOrSuite(t *testing.T) {
	names := dxh.ProductInstanceNames(40123)
	if names.IsDefault() {
		t.Fatal("product instance uses the default instance name")
	}
	if names.Name == dxh.SuiteInstanceName {
		t.Fatalf("product instance name %q equals the suite instance name", names.Name)
	}
	if err := instance.ValidateName(names.Name); err != nil {
		t.Fatalf("product instance name: %v", err)
	}
	if names.Port != 40123 || names.Image != dxh.TestImage {
		t.Errorf("names = %+v; want port 40123 and image %s", names, dxh.TestImage)
	}
}

func TestProductInstanceCleanupNeverTargetsDefaultObjects(t *testing.T) {
	def := instance.Default()
	forbidden := []string{def.Container(), def.Volume(), def.MasterKeySecret(), def.TLSCertSecret(), def.TLSKeySecret()}
	names := dxh.ProductInstanceNames(40123)
	cleanup := dxh.ProductInstanceCleanup(names)
	if len(cleanup) == 0 {
		t.Fatal("no cleanup commands")
	}
	for _, args := range cleanup {
		for _, f := range forbidden {
			if slices.Contains(args, f) {
				t.Errorf("cleanup %v targets default instance object %q", args, f)
			}
		}
	}
	wantTargets := []string{names.Container(), names.Volume(), names.MasterKeySecret(), names.TLSCertSecret(), names.TLSKeySecret()}
	for _, want := range wantTargets {
		found := slices.ContainsFunc(cleanup, func(args []string) bool { return slices.Contains(args, want) })
		if !found {
			t.Errorf("cleanup does not remove %q", want)
		}
	}
}
