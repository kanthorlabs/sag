package cli

import (
	"fmt"
	"io"
	"strings"
	"text/tabwriter"

	"github.com/kanthorlabs/sag/internal/credential"
)

func printResourceBlock(w io.Writer, e credential.Entry, showContainerRunning bool) {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	agents := strings.Join(e.Agents, ",")
	if agents == "" {
		agents = "-"
	}
	fmt.Fprintf(tw, "name:\t%s\n", e.Name)
	fmt.Fprintf(tw, "kind:\t%s\n", e.Kind)
	fmt.Fprintf(tw, "description:\t%s\n", e.Description)
	fmt.Fprintf(tw, "tls:\t%s\n", e.TLS)
	fmt.Fprintf(tw, "agents:\t%s\n", agents)
	if showContainerRunning && e.ContainerRunning != nil {
		fmt.Fprintf(tw, "container_running:\t%v\n", *e.ContainerRunning)
	}
	tw.Flush()

	if len(e.Secrets) > 0 {
		fmt.Fprintln(w)
		stw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
		fmt.Fprintln(stw, "NAME\tBACKEND\tROLE\tEXISTS\tOWNED\tMOUNTED\tCREATED")
		for _, s := range e.Secrets {
			fmt.Fprintf(stw, "%s\t%s\t%s\t%s\t%v\t%s\t%s\n",
				s.Name, s.Backend, s.Role,
				nullBoolStr(s.Exists), s.Owned, nullBoolStr(s.Mounted), nullTimeStr(s.CreatedAt))
		}
		stw.Flush()
	}
}
