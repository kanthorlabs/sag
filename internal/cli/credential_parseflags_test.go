package cli

import (
	"flag"

	"github.com/kanthorlabs/sag/internal/core"
	"github.com/kanthorlabs/sag/internal/credential"
	"github.com/kanthorlabs/sag/internal/secret"
)

func parseCredentialCreateFlags(args []string, std IO) (credential.CreateOptions, bool) {
	fs := credentialCreateNewFlags()
	positionals, err := parseInterspersed(fs, args)
	if err != nil || len(positionals) == 0 {
		return credential.CreateOptions{}, false
	}
	name := positionals[0]

	backendFlag := fs.Lookup("backend").Value.String()
	group := fs.Lookup("group").Value.String()
	tls := core.TLSMode(fs.Lookup("tls").Value.String())
	switch tls {
	case core.TLSDisable, core.TLSVerifyFull, core.TLSInsecureSkipVerify:
	default:
		return credential.CreateOptions{}, false
	}

	var backend string
	switch backendFlag {
	case "", backendFlagPodman:
		backend = secret.BackendPodman
	case secret.BackendAWSSM:
		backend = secret.BackendAWSSM
	default:
		return credential.CreateOptions{}, false
	}

	var backendExplicit bool
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "backend" {
			backendExplicit = true
		}
	})

	agents := []string(*fs.Lookup("agent").Value.(*multiFlag))

	return credential.CreateOptions{
		Name:            name,
		Kind:            fs.Lookup("kind").Value.String(),
		Backend:         backend,
		Group:           group,
		TLS:             tls,
		BackendExplicit: backendExplicit,
		Via:             fs.Lookup("via").Value.String(),
		Stdin:           fs.Lookup("stdin").Value.String() == "true",
		Agents:          agents,
		Description:     fs.Lookup("description").Value.String(),
		StdinReader:     std.In,
		Out:             std.Out,
		Err:             std.Err,
	}, true
}
