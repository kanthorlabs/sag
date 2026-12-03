package cli

import (
	"fmt"
	"io"
	"strings"
	"text/tabwriter"

	"github.com/kanthorlabs/sag/internal/credential"
)

func printDepTable(w io.Writer, deps []credential.DepEntry) {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "NAME\tKIND\tREGION\tPROFILE\tSTATE\tUSED-BY\tSECRET-EXISTS")
	for _, d := range deps {
		usedBy := strings.Join(d.UsedBy, ",")
		if usedBy == "" {
			usedBy = "-"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
			d.Name, d.Kind, d.Region, d.Profile, d.State, usedBy, nullBoolStr(d.Secret.Exists))
	}
	tw.Flush()
}

func printDepInspect(w io.Writer, d credential.DepEntry) {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	usedBy := strings.Join(d.UsedBy, ",")
	if usedBy == "" {
		usedBy = "-"
	}
	fmt.Fprintf(tw, "name:\t%s\n", d.Name)
	fmt.Fprintf(tw, "kind:\t%s\n", d.Kind)
	fmt.Fprintf(tw, "region:\t%s\n", d.Region)
	fmt.Fprintf(tw, "profile:\t%s\n", d.Profile)
	fmt.Fprintf(tw, "state:\t%s\n", d.State)
	fmt.Fprintf(tw, "used_by:\t%s\n", usedBy)
	tw.Flush()

	fmt.Fprintln(w)
	stw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(stw, "NAME\tBACKEND\tEXISTS\tCREATED")
	sec := d.Secret
	fmt.Fprintf(stw, "%s\t%s\t%s\t%s\n",
		sec.Name, sec.Backend, nullBoolStr(sec.Exists), nullTimeStr(sec.CreatedAt))
	stw.Flush()
}
