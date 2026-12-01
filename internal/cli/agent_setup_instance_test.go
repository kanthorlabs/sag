package cli

import (
	"testing"

	"github.com/kanthorlabs/sag/internal/agentsetup"
)

func TestAgentSetupUsesInstanceURL(t *testing.T) {
	writeInstanceConfigDir(t, instanceHeaderBaseYAML+"instance:\n  name: sag-e2e\n  port: 18443\n")

	opts, err := withHostInstance(agentsetup.Options{})
	if err != nil {
		t.Fatalf("withHostInstance: %v", err)
	}
	if opts.Names.Name != "sag-e2e" {
		t.Errorf("Names.Name = %q; want sag-e2e", opts.Names.Name)
	}
	if opts.URL != "https://localhost:18443/mcp" {
		t.Errorf("URL = %q; want https://localhost:18443/mcp", opts.URL)
	}

	opts, err = withHostInstance(agentsetup.Options{URL: "https://peer.example:18443/mcp"})
	if err != nil {
		t.Fatalf("withHostInstance: %v", err)
	}
	if opts.URL != "https://peer.example:18443/mcp" {
		t.Errorf("URL = %q; want the --url value kept", opts.URL)
	}
}
