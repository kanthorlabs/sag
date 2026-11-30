package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/oklog/ulid/v2"

	"github.com/kanthorlabs/sag/internal/core"
	"github.com/kanthorlabs/sag/internal/depstatus"
	"github.com/kanthorlabs/sag/internal/inventory"
)

const (
	dependencyStatusName         = "dependency_status"
	dependencyRefreshName        = "dependency_refresh"
	messageDependencyStatusArgs  = "arguments must be an empty JSON object"
	messageDependencyRefreshArgs = "arguments must be a JSON object with a string name"
	messageDependencyNotFound    = "dependency %s: not found"
)

func refreshAnnotations() *mcp.ToolAnnotations {
	falseVal := false
	return &mcp.ToolAnnotations{
		ReadOnlyHint:    false,
		DestructiveHint: &falseVal,
		IdempotentHint:  true,
		OpenWorldHint:   &falseVal,
	}
}

func addDepTools(srv *mcp.Server, inv visibility, calls caller, src depstatus.Source, added map[string]bool) {
	added[dependencyStatusName] = true
	added[dependencyRefreshName] = true

	const loginHint = "When state is login_required, show login_command to the user. The user runs it on the host. Then call dependency_refresh."

	srv.AddTool(&mcp.Tool{
		Name:         dependencyStatusName,
		Description:  "List the status of the dependencies visible to this agent. " + loginHint,
		InputSchema:  dependencyStatusInputSchema,
		OutputSchema: dependencyStatusOutputSchema,
		Annotations:  readOnlyAnnotations(),
	}, dependencyStatus(inv, calls, src))

	srv.AddTool(&mcp.Tool{
		Name:         dependencyRefreshName,
		Description:  "Refresh a dependency and return its updated status. " + loginHint,
		InputSchema:  dependencyRefreshInputSchema,
		OutputSchema: dependencyRefreshOutputSchema,
		Annotations:  refreshAnnotations(),
	}, dependencyRefresh(inv, calls, src))
}

func dependencyStatus(inv visibility, calls caller, src depstatus.Source) mcp.ToolHandler {
	return func(_ context.Context, req *mcp.CallToolRequest) (result *mcp.CallToolResult, err error) {
		preq := toolRequest(req, ulid.Make().String())
		preq.Operation = dependencyStatusName
		audited := false
		defer func() {
			if recover() != nil {
				result, err = panicResult(calls, preq, audited)
			}
		}()
		if !emptyArguments(req.Params.Arguments) {
			audited = true
			return errorResult(preq.ID, calls.Reject(preq, core.NewError(core.CodeInvalidArgument, messageDependencyStatusArgs)))
		}
		visible := visibleDepNames(inv, preq.Sub)
		var deps []depstatus.Entry
		for _, e := range src.Entries() {
			if visible[e.Name] {
				deps = append(deps, e)
			}
		}
		if deps == nil {
			deps = []depstatus.Entry{}
		}
		out := DependencyStatusOutput{Dependencies: deps}
		audited = true
		if err := calls.Listed(preq, len(out.Dependencies)); err != nil {
			return errorResult(preq.ID, err)
		}
		return successResult(preq.ID, out)
	}
}

func dependencyRefresh(inv visibility, calls caller, src depstatus.Source) mcp.ToolHandler {
	return func(ctx context.Context, req *mcp.CallToolRequest) (result *mcp.CallToolResult, err error) {
		preq := toolRequest(req, ulid.Make().String())
		preq.Operation = dependencyRefreshName
		audited := false
		defer func() {
			if recover() != nil {
				result, err = panicResult(calls, preq, audited)
			}
		}()
		raw := json.RawMessage(req.Params.Arguments)
		if len(raw) == 0 {
			raw = json.RawMessage(`{}`)
		}
		var input DependencyRefreshInput
		if err := json.Unmarshal(raw, &input); err != nil || input.Name == "" || hasExtraKeys(raw, "name") {
			audited = true
			return errorResult(preq.ID, calls.Reject(preq, core.NewError(core.CodeInvalidArgument, messageDependencyRefreshArgs)))
		}
		preq.Resource = input.Name
		visible := visibleDepNames(inv, preq.Sub)
		if !visible[input.Name] {
			audited = true
			msg := fmt.Sprintf(messageDependencyNotFound, input.Name)
			return errorResult(preq.ID, calls.Reject(preq, core.NewError(core.CodeNotFound, msg)))
		}
		entry, refreshErr := src.Refresh(ctx, input.Name)
		if errors.Is(refreshErr, depstatus.ErrNotFound) {
			audited = true
			msg := fmt.Sprintf(messageDependencyNotFound, input.Name)
			return errorResult(preq.ID, calls.Reject(preq, core.NewError(core.CodeNotFound, msg)))
		}
		if refreshErr != nil {
			audited = true
			return errorResult(preq.ID, calls.Reject(preq, core.NewError(core.CodeInternal, messageInternal)))
		}
		out := DependencyRefreshOutput{Dependency: entry}
		audited = true
		if err := calls.Listed(preq, 1); err != nil {
			return errorResult(preq.ID, err)
		}
		return successResult(preq.ID, out)
	}
}

func visibleDepNames(inv visibility, sub string) map[string]bool {
	out := map[string]bool{}
	if sub == "" {
		return out
	}
	for _, e := range inv.Visible(sub) {
		if e.Status != inventory.StatusServed || !slices.Contains(e.Agents, sub) {
			continue
		}
		for _, dep := range e.Via {
			out[dep] = true
		}
	}
	return out
}

func hasExtraKeys(raw json.RawMessage, allowed ...string) bool {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		return false
	}
	for k := range m {
		found := false
		for _, a := range allowed {
			if k == a {
				found = true
				break
			}
		}
		if !found {
			return true
		}
	}
	return false
}
