//go:build e2e

package e2e

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/kanthorlabs/sag/e2e/harness"
)

const jwtGenerateSub = "ac04"

func init() {
	harness.Register(harness.AC{
		ID:     "AC04",
		Phase:  harness.PhaseParallel,
		Agents: []harness.AgentSpec{{Sub: jwtGenerateSub, Name: "AC04"}},
		Resources: []harness.ResourceSpec{{
			Name:       "ac04",
			Containers: []string{harness.ContainerSAG},
			Agents:     []string{jwtGenerateSub},
		}},
		Run: runJWTGenerateRefuses,
	})
}

func outputContainsJWT(output string) bool {
	return strings.Contains(output, "eyJ")
}

func runJWTGenerateRefuses(t *testing.T, env harness.Env) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	t.Run("control", func(t *testing.T) {
		raw, err := env.Token(ctx, harness.ContainerSAG, jwtGenerateSub)
		if err != nil {
			t.Fatalf("jwt generate %s on a terminal: %v", jwtGenerateSub, err)
		}
		if strings.Count(raw, ".") != 2 {
			t.Fatalf("jwt generate %s on a terminal printed no JWT", jwtGenerateSub)
		}
	})

	t.Run("no terminal", func(t *testing.T) {
		res, err := env.Podman(ctx, "exec", env.ContainerName(harness.ContainerSAG), "sag", "jwt", "generate", jwtGenerateSub)
		if err != nil {
			t.Fatalf("podman exec: %v", err)
		}
		if res.ExitCode == 0 {
			t.Fatal("jwt generate without a terminal exited 0")
		}
		if !strings.Contains(res.Stderr, "must be terminals") {
			t.Fatalf("jwt generate without a terminal: stderr %q; want the terminal cause", res.Stderr)
		}
		if outputContainsJWT(res.Stdout) || outputContainsJWT(res.Stderr) {
			t.Fatal("jwt generate without a terminal printed a JWT")
		}
	})

	t.Run("unknown sub", func(t *testing.T) {
		tty, err := env.ExecTTY(ctx, harness.ContainerSAG, "sag", "jwt", "generate", "nobody")
		if err != nil {
			t.Fatalf("podman exec -it: %v", err)
		}
		res, err := tty.Wait(ctx)
		if err != nil {
			t.Fatalf("wait: %v", err)
		}
		if res.ExitCode == 0 {
			t.Fatal("jwt generate nobody exited 0")
		}
		if !strings.Contains(res.Stdout+res.Stderr, "not in the agents list") {
			t.Fatalf("jwt generate nobody: output %q; want the agents list cause", res.Stdout+res.Stderr)
		}
		if outputContainsJWT(res.Stdout) || outputContainsJWT(res.Stderr) {
			t.Fatal("jwt generate nobody printed a JWT")
		}
	})
}
