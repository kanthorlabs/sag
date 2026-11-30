package mcpserver

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/kanthorlabs/sag/internal/core"
	"github.com/kanthorlabs/sag/internal/depstatus"
	"github.com/kanthorlabs/sag/internal/inventory"
)

type fakeSource struct {
	entries   []depstatus.Entry
	refreshFn func(ctx context.Context, name string) (depstatus.Entry, error)
}

func (f *fakeSource) Entries() []depstatus.Entry {
	return f.entries
}

func (f *fakeSource) Refresh(ctx context.Context, name string) (depstatus.Entry, error) {
	if f.refreshFn != nil {
		return f.refreshFn(ctx, name)
	}
	for _, e := range f.entries {
		if e.Name == name {
			return e, nil
		}
	}
	return depstatus.Entry{}, depstatus.ErrNotFound
}

func depServerHandler(entries []inventory.Entry, calls caller, src depstatus.Source) *mcp.Server {
	inv := &laxInventory{entries: entries}
	return newServer(inv, calls, "test", src)
}

func depConnect(t *testing.T, entries []inventory.Entry, calls caller, src depstatus.Source, sub string) *mcp.ClientSession {
	t.Helper()
	handler := auth.RequireBearerToken(subAsToken, nil)(Handler(depServerHandler(entries, calls, src)))
	return connect(t, handler, sub)
}

func statusResult(t *testing.T, session *mcp.ClientSession) DependencyStatusOutput {
	t.Helper()
	res := callTool(t, session, dependencyStatusName, map[string]any{})
	if res.IsError {
		t.Fatalf("dependency_status returned error: %s", textContent(t, res))
	}
	raw, _ := json.Marshal(res.StructuredContent)
	var out DependencyStatusOutput
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func refreshResult(t *testing.T, session *mcp.ClientSession, name string) DependencyRefreshOutput {
	t.Helper()
	res := callTool(t, session, dependencyRefreshName, map[string]any{"name": name})
	if res.IsError {
		t.Fatalf("dependency_refresh returned error: %s", textContent(t, res))
	}
	raw, _ := json.Marshal(res.StructuredContent)
	var out DependencyRefreshOutput
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestDepStatusVisibleDepsOnly(t *testing.T) {
	src := &fakeSource{entries: []depstatus.Entry{
		{Name: "eu-bastion", Kind: "aws-ssm", State: depstatus.StateReady},
		{Name: "us-bastion", Kind: "aws-ssm", State: depstatus.StateReady},
	}}
	entries := []inventory.Entry{
		{Name: "res-eu", Kind: "postgres", Capabilities: []string{"sql"}, Agents: []string{"agent1"}, Via: []string{"eu-bastion"}, Status: inventory.StatusServed},
		{Name: "res-us", Kind: "postgres", Capabilities: []string{"sql"}, Agents: []string{"agent2"}, Via: []string{"us-bastion"}, Status: inventory.StatusServed},
	}
	session := depConnect(t, entries, &recordingCaller{}, src, "agent1")
	out := statusResult(t, session)
	if len(out.Dependencies) != 1 || out.Dependencies[0].Name != "eu-bastion" {
		t.Fatalf("dependencies = %+v; want [eu-bastion]", out.Dependencies)
	}
}

func TestDepStatusEmptyForAgentWithoutVia(t *testing.T) {
	src := &fakeSource{entries: []depstatus.Entry{
		{Name: "eu-bastion", Kind: "aws-ssm", State: depstatus.StateReady},
	}}
	entries := []inventory.Entry{
		{Name: "res-novia", Kind: "postgres", Capabilities: []string{"sql"}, Agents: []string{"agent-novia"}, Status: inventory.StatusServed},
	}
	session := depConnect(t, entries, &recordingCaller{}, src, "agent-novia")
	out := statusResult(t, session)
	if len(out.Dependencies) != 0 {
		t.Fatalf("dependencies = %+v; want empty", out.Dependencies)
	}
}

func TestDepRefreshHiddenSameAsUnknown(t *testing.T) {
	const depName = "eu-bastion"

	srcWithDep := &fakeSource{entries: []depstatus.Entry{
		{Name: depName, Kind: "aws-ssm", State: depstatus.StateReady},
	}}
	srcWithoutDep := &fakeSource{entries: []depstatus.Entry{}}

	entries := []inventory.Entry{
		{Name: "res-other", Kind: "postgres", Capabilities: []string{"sql"}, Agents: []string{"agent-other"}, Via: []string{"other-dep"}, Status: inventory.StatusServed},
	}

	sessionHidden := depConnect(t, entries, &recordingCaller{}, srcWithDep, "agent-other")
	resHidden := callTool(t, sessionHidden, dependencyRefreshName, map[string]any{"name": depName})
	if !resHidden.IsError {
		t.Fatal("hidden dep: want error")
	}
	hiddenObj := errorObject(t, resHidden)

	sessionUnknown := depConnect(t, entries, &recordingCaller{}, srcWithoutDep, "agent-other")
	resUnknown := callTool(t, sessionUnknown, dependencyRefreshName, map[string]any{"name": depName})
	if !resUnknown.IsError {
		t.Fatal("unknown dep: want error")
	}
	unknownObj := errorObject(t, resUnknown)

	if hiddenObj["code"] != string(core.CodeNotFound) {
		t.Fatalf("hidden code = %s; want not_found", hiddenObj["code"])
	}
	if unknownObj["code"] != string(core.CodeNotFound) {
		t.Fatalf("unknown code = %s; want not_found", unknownObj["code"])
	}
	if hiddenObj["message"] != unknownObj["message"] {
		t.Fatalf("messages differ: hidden=%q unknown=%q", hiddenObj["message"], unknownObj["message"])
	}
	want := "dependency " + depName + ": not found"
	if hiddenObj["message"] != want {
		t.Fatalf("hidden message = %q; want %q", hiddenObj["message"], want)
	}
}

func TestDepRefreshLoginRequired(t *testing.T) {
	src := &fakeSource{entries: []depstatus.Entry{
		{Name: "eu-bastion", Kind: "aws-ssm", State: depstatus.StateLoginRequired, LoginCommand: depstatus.LoginCommand},
	}}
	entries := []inventory.Entry{
		{Name: "res-lr", Kind: "postgres", Capabilities: []string{"sql"}, Agents: []string{"agent-lr"}, Via: []string{"eu-bastion"}, Status: inventory.StatusServed},
	}
	session := depConnect(t, entries, &recordingCaller{}, src, "agent-lr")
	out := refreshResult(t, session, "eu-bastion")
	if out.Dependency.State != depstatus.StateLoginRequired {
		t.Fatalf("state = %s; want login_required", out.Dependency.State)
	}
	if out.Dependency.LoginCommand != depstatus.LoginCommand {
		t.Fatalf("login_command = %q; want %q", out.Dependency.LoginCommand, depstatus.LoginCommand)
	}
}

func TestDepStatusOneAuditRecord(t *testing.T) {
	src := &fakeSource{entries: []depstatus.Entry{
		{Name: "eu-bastion", Kind: "aws-ssm", State: depstatus.StateReady},
	}}
	entries := []inventory.Entry{
		{Name: "res-audit-s", Kind: "postgres", Capabilities: []string{"sql"}, Agents: []string{"agt-audit-s"}, Via: []string{"eu-bastion"}, Status: inventory.StatusServed},
	}
	calls := &recordingCaller{}
	session := depConnect(t, entries, calls, src, "agt-audit-s")

	callTool(t, session, dependencyStatusName, map[string]any{})
	if n := calls.audited(); n != 1 {
		t.Fatalf("audit records = %d; want 1", n)
	}
	if calls.listed[0].Operation != dependencyStatusName {
		t.Fatalf("operation = %q; want %q", calls.listed[0].Operation, dependencyStatusName)
	}
}

func TestDepRefreshOneAuditRecord(t *testing.T) {
	src := &fakeSource{entries: []depstatus.Entry{
		{Name: "eu-bastion", Kind: "aws-ssm", State: depstatus.StateReady},
	}}
	entries := []inventory.Entry{
		{Name: "res-audit-r", Kind: "postgres", Capabilities: []string{"sql"}, Agents: []string{"agt-audit-r"}, Via: []string{"eu-bastion"}, Status: inventory.StatusServed},
	}
	calls := &recordingCaller{}
	session := depConnect(t, entries, calls, src, "agt-audit-r")

	callTool(t, session, dependencyRefreshName, map[string]any{"name": "eu-bastion"})
	if n := calls.audited(); n != 1 {
		t.Fatalf("audit records = %d; want 1", n)
	}
	if calls.listed[0].Operation != dependencyRefreshName {
		t.Fatalf("operation = %q; want %q", calls.listed[0].Operation, dependencyRefreshName)
	}
	if calls.listed[0].Resource != "eu-bastion" {
		t.Fatalf("resource = %q; want eu-bastion", calls.listed[0].Resource)
	}
}

func TestDepRefreshRejectsMissingName(t *testing.T) {
	src := &fakeSource{}
	session := depConnect(t, nil, &recordingCaller{}, src, "agt-schema")
	res := callTool(t, session, dependencyRefreshName, map[string]any{})
	if !res.IsError {
		t.Fatal("missing name: want error")
	}
	if errorObject(t, res)["code"] != string(core.CodeInvalidArgument) {
		t.Fatalf("code = %s; want invalid_argument", errorObject(t, res)["code"])
	}
}

func TestDepRefreshRejectsExtraArgs(t *testing.T) {
	src := &fakeSource{}
	session := depConnect(t, nil, &recordingCaller{}, src, "agt-extra")
	res := callTool(t, session, dependencyRefreshName, map[string]any{"name": "eu-bastion", "extra": "bad"})
	if !res.IsError {
		t.Fatal("extra arg: want error")
	}
	if errorObject(t, res)["code"] != string(core.CodeInvalidArgument) {
		t.Fatalf("code = %s; want invalid_argument", errorObject(t, res)["code"])
	}
}

func TestDepStatusNotRegisteredWithoutSource(t *testing.T) {
	inv := &laxInventory{}
	calls := &recordingCaller{}
	handler := auth.RequireBearerToken(subAsToken, nil)(Handler(newServer(inv, calls, "test")))
	session := connect(t, handler, "agt-nosrc")
	res := callTool(t, session, dependencyStatusName, map[string]any{})
	if !res.IsError {
		t.Fatal("no source: want unknown tool error")
	}
	if errorObject(t, res)["message"] != "unknown tool" {
		t.Fatalf("message = %q; want unknown tool", errorObject(t, res)["message"])
	}
}

func TestDepStatusBreakProof(t *testing.T) {
	src := &fakeSource{entries: []depstatus.Entry{
		{Name: "eu-bastion", Kind: "aws-ssm", State: depstatus.StateReady},
	}}
	entries := []inventory.Entry{
		{Name: "res-bp", Kind: "postgres", Capabilities: []string{"sql"}, Agents: []string{"agt-bp-s"}, Via: []string{"eu-bastion"}, Status: inventory.StatusServed},
	}
	session := depConnect(t, entries, &recordingCaller{}, src, "agt-bp-s")
	out := statusResult(t, session)
	if len(out.Dependencies) != 1 {
		t.Fatalf("FAIL: expected 1 dep, got %d — the visibility filter is broken", len(out.Dependencies))
	}
}

func TestDepRefreshBreakProof(t *testing.T) {
	src := &fakeSource{entries: []depstatus.Entry{
		{Name: "eu-bastion", Kind: "aws-ssm", State: depstatus.StateReady},
	}}
	entries := []inventory.Entry{
		{Name: "res-bp2", Kind: "postgres", Capabilities: []string{"sql"}, Agents: []string{"agt-bp-r"}, Via: []string{"eu-bastion"}, Status: inventory.StatusServed},
	}
	session := depConnect(t, entries, &recordingCaller{}, src, "agt-bp-r")
	out := refreshResult(t, session, "eu-bastion")
	if out.Dependency.Name != "eu-bastion" {
		t.Fatalf("FAIL: dep name = %q — the refresh is broken", out.Dependency.Name)
	}
}

var _ depstatus.Source = (*fakeSource)(nil)
