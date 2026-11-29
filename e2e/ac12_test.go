//go:build e2e

package e2e

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kanthorlabs/sag/e2e/harness"
)

const (
	operatorSub         = "ac12"
	operatorResource    = "citext"
	operatorDatabase    = "sag_citext"
	operatorCheckPrefix = "check operator_names: pass: "
	citextOperator      = "~~*"
)

func init() {
	harness.Register(harness.AC{
		ID:     "AC12",
		Phase:  harness.PhaseParallel,
		Agents: []harness.AgentSpec{{Sub: operatorSub, Name: "AC12"}},
		Resources: []harness.ResourceSpec{{
			Name:       operatorResource,
			Containers: []string{harness.ContainerSAG},
			Database:   operatorDatabase,
			Agents:     []string{operatorSub},
		}},
		Fixture: "CREATE EXTENSION IF NOT EXISTS citext",
		Run:     runOperatorCollision,
	})
}

func runOperatorCollision(t *testing.T, env harness.Env) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	res, err := env.Exec(ctx, harness.ContainerSAG, "sag", "resource", "test", operatorResource)
	if err != nil {
		t.Fatalf("podman exec sag resource test %s: %v", operatorResource, err)
	}
	if res.ExitCode != 0 {
		t.Fatalf("sag resource test %s exited %d; output %q", operatorResource, res.ExitCode, res.Stdout+res.Stderr)
	}
	for _, line := range strings.Split(res.Stdout, "\n") {
		quoted, ok := strings.CutPrefix(strings.TrimSpace(line), operatorCheckPrefix)
		if !ok {
			continue
		}
		names, err := strconv.Unquote(quoted)
		if err != nil {
			t.Fatalf("operator_names detail %q is not a quoted string: %v", quoted, err)
		}
		if slices.Contains(strings.Fields(names), citextOperator) {
			return
		}
	}
	t.Fatalf("sag resource test %s output %q; want the citext operator %s in operator_names", operatorResource, res.Stdout, citextOperator)
}
