package cli

import (
	"fmt"

	"github.com/kanthorlabs/sag/internal/secret"
)

func secretCat(args []string, std IO) int {
	if len(args) != 1 {
		fmt.Fprintln(std.Err, "usage: sag secret cat <name>")
		return ExitUsage
	}
	name := args[0]

	if std.IsTerminal(std.Out) {
		fmt.Fprintln(std.Err, "sag: secret cat: stdout is a terminal")
		return ExitRefusal
	}

	creds, err := secret.Load(paths.Secrets, paths.SecretUID, []string{name})
	if err != nil {
		return fail(std, err)
	}

	if _, err := std.Out.Write(creds[name].Reveal()); err != nil {
		return fail(std, fmt.Errorf("secret cat: write: %w", err))
	}

	return ExitOK
}
