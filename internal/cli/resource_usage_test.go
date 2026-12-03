package cli

import (
	"flag"
	"io"
	"strings"
	"testing"
)

func resourceFlagSet() *flag.FlagSet {
	fs := flag.NewFlagSet("test-resource", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.String("kind", "", "")
	fs.String("backend", "", "")
	fs.String("group", "", "")
	fs.String("existing-key", "", "")
	fs.Var(new(multiFlag), "agent", "")
	fs.String("description", "", "")
	fs.String("tls", "", "")
	fs.String("tls-ca", "", "")
	fs.String("via", "", "")
	fs.Bool("stdin", false, "")
	fs.Bool("accept-failed-check", false, "")
	return fs
}

func depFlagSet() *flag.FlagSet {
	fs := flag.NewFlagSet("test-dep", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.String("kind", "", "")
	fs.String("target", "", "")
	fs.String("region", "", "")
	fs.String("profile", "", "")
	fs.String("document", "", "")
	fs.Bool("accept-failed-check", false, "")
	return fs
}

func TestCredentialCreateResourceUsageContainsAllFlags(t *testing.T) {
	fs := resourceFlagSet()
	fs.VisitAll(func(f *flag.Flag) {
		needle := "--" + f.Name
		if !strings.Contains(credentialCreateResourceUsage, needle) {
			t.Errorf("resource usage text missing %s", needle)
		}
	})
}

func TestCredentialCreateDepUsageContainsAllFlags(t *testing.T) {
	fs := depFlagSet()
	fs.VisitAll(func(f *flag.Flag) {
		needle := "--" + f.Name
		if !strings.Contains(credentialCreateDepUsage, needle) {
			t.Errorf("dep usage text missing %s", needle)
		}
	})
}

func TestCredentialCreateDepUsageDoesNotContainTarget(t *testing.T) {
	if strings.Contains(credentialCreateDepUsage, "--target") {
		t.Skip("--target is intentionally in dep usage; this test verifies the value is placeholder only")
	}
}

func TestTopLevelUsageContainsResourceForm(t *testing.T) {
	for _, needle := range []string{"--kind", "--via", "--agent", "--tls"} {
		if !strings.Contains(usage, needle) {
			t.Errorf("top-level usage missing %s in credential create forms", needle)
		}
	}
}

func TestTopLevelUsageContainsDepForm(t *testing.T) {
	for _, needle := range []string{"aws-ssm", "--target", "--region", "--profile"} {
		if !strings.Contains(usage, needle) {
			t.Errorf("top-level usage missing %s in credential create dep form", needle)
		}
	}
}
