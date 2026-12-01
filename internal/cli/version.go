package cli

import (
	"flag"
	"fmt"

	"github.com/kanthorlabs/sag/internal/image"
)

const versionUsage = "usage: sag version"

func versionRun(_ *flag.FlagSet, positionals []string, std IO) int {
	if len(positionals) != 0 {
		fmt.Fprintln(std.Err, versionUsage)
		return ExitUsage
	}
	if std.Mode != ModeHost {
		fmt.Fprintf(std.Out, "sag %s\n", Version)
		return ExitOK
	}
	ref, _ := image.Reference()
	fmt.Fprintf(std.Out, "sag %s %s\n", Version, ref)
	return ExitOK
}
