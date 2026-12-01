package cli

import (
	"flag"
	"fmt"
	"io"
	"strings"
)

func synopsisLine(tc treeCmd) string {
	name := "sag " + strings.Join(tc.path, " ")
	if tc.synopsisArgs == "" {
		return "usage: " + name
	}
	return "usage: " + name + " " + tc.synopsisArgs
}

func renderHelp(tc treeCmd, w io.Writer) {
	fmt.Fprintln(w, synopsisLine(tc))
	fs := tc.newFlags()
	var anyFlag bool
	fs.VisitAll(func(_ *flag.Flag) { anyFlag = true })
	if !anyFlag {
		return
	}
	fmt.Fprintln(w)
	fmt.Fprintln(w, "flags:")
	fs.VisitAll(func(f *flag.Flag) {
		typeName, usage := flag.UnquoteUsage(f)
		var flagSpec string
		if typeName != "" {
			flagSpec = "--" + f.Name + " <" + typeName + ">"
		} else {
			flagSpec = "--" + f.Name
		}
		switch {
		case f.DefValue != "" && f.DefValue != "false" && usage != "":
			fmt.Fprintf(w, "  %-30s %s (default %q)\n", flagSpec, usage, f.DefValue)
		case f.DefValue != "" && f.DefValue != "false":
			fmt.Fprintf(w, "  %-30s (default %q)\n", flagSpec, f.DefValue)
		case usage != "":
			fmt.Fprintf(w, "  %-30s %s\n", flagSpec, usage)
		default:
			fmt.Fprintf(w, "  %s\n", flagSpec)
		}
	})
}

func renderTopUsage(w io.Writer) {
	for _, tc := range treeCmds {
		if !tc.hidden {
			fmt.Fprintln(w, synopsisLine(tc))
		}
	}
}
