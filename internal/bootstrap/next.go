package bootstrap

import (
	"context"
	"fmt"
	"io"
	"path/filepath"

	"github.com/kanthorlabs/sag/internal/agentsetup"
	"github.com/kanthorlabs/sag/internal/cloud"
)

func (d Deps) printEndpoint(ctx context.Context, s *State, as *agentRunState) error {
	fmt.Fprintln(d.Print, "https://localhost:8443/mcp")

	cmd := "sag credential create <name> --kind postgres"
	if len(as.completed) > 0 {
		for _, c := range as.completed {
			cmd += " --agent " + c.sub
		}
	} else {
		cmd += " --agent <sub>"
	}
	fmt.Fprintln(d.Print, cmd)

	completedSet := make(map[agentsetup.Harness]bool)
	for _, c := range as.completed {
		completedSet[c.harness] = true
	}
	for _, det := range as.detected {
		if !completedSet[det.harness] {
			fmt.Fprintln(d.Print, "sag agent setup "+string(det.harness))
		}
	}

	if s.TailscaleState.SkipReason == "" && s.TailscaleState.Address != "" {
		printTailscaleSteps(d.Print, s.TailscaleState.Address)
	}

	suggestCloudLogins(d.Print, s)
	pathEnv := ""
	if d.Environ != nil {
		if env := d.Environ(); env != nil {
			pathEnv = env["PATH"]
		}
	}
	detectUnsupportedCLIs(d.Print, pathEnv)

	if as.caConflict {
		return errCATrustConflict
	}
	return nil
}

func suggestCloudLogins(w io.Writer, s *State) {
	configPath := filepath.Join(s.Home, ".aws", "config")
	profiles, err := cloud.AWS.SSOProfiles(configPath)
	if err != nil || len(profiles) == 0 {
		return
	}
	for _, p := range profiles {
		fmt.Fprintln(w, "info aws profile "+p+" found; to create a dependency:")
		fmt.Fprintln(w, "info   sag credential create <dep> --kind aws-ssm --profile "+p+" --target <id> --region <region>")
		fmt.Fprintln(w, "info   sag agent setup claude-code --login-hook yes")
	}
}

func detectUnsupportedCLIs(w io.Writer, pathEnv string) {
	for _, p := range []cloud.Provider{cloud.Az, cloud.GCloud} {
		if p.InPATH(pathEnv) {
			fmt.Fprintln(w, "info "+p.Name()+" cli found; not supported in this version")
		}
	}
}

func printTailscaleSteps(w io.Writer, addr string) {
	steps := []string{
		"Second machine steps:",
		"1. Install sag (see docs/plan/dev-setup.md), without sag bootstrap.",
		"2. Create <cfg> with mode 0700. Copy <cfg>/ca.pem of this machine to <cfg>/ca.pem on the second machine.",
		"3. On this machine: sag credential create <name> --kind <kind> --agent <sub>",
		"4. On this machine: sag jwt generate <sub>",
		"5. On the second machine: sag agent setup <harness> --url https://" + addr + ":8443/mcp --sub <sub>",
		"6. After each certificate renewal, copy <cfg>/ca.pem again.",
	}
	for _, step := range steps {
		fmt.Fprintln(w, step)
	}
}
