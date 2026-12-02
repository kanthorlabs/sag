package dxh_test

import (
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
