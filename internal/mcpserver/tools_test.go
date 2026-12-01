package mcpserver

import (
	"context"
	"slices"
	"testing"

	"github.com/kanthorlabs/sag/internal/inventory"
)

func TestToolNamesMatchServerRegistration(t *testing.T) {
	session := auditSession(t, &laxInventory{entries: []inventory.Entry{servedEntry("r", "sub")}}, &recordingCaller{}, "sub")
	res, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	got := make([]string, 0, len(res.Tools))
	for _, tool := range res.Tools {
		got = append(got, tool.Name)
	}

	want := ToolNames()
	if len(got) != len(want) {
		t.Fatalf("server registered %d tools %v; ToolNames() returns %d %v", len(got), got, len(want), want)
	}
	for _, name := range want {
		if !slices.Contains(got, name) {
			t.Errorf("ToolNames() has %q but server did not register it", name)
		}
	}
	for _, name := range got {
		if !slices.Contains(want, name) {
			t.Errorf("server registered %q but ToolNames() does not include it", name)
		}
	}
}
