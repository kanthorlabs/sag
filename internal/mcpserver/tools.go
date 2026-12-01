package mcpserver

import "github.com/kanthorlabs/sag/internal/sql"

func ToolNames() []string {
	names := []string{ListResourcesName}
	for _, c := range registeredCapabilities() {
		if c.Name != sql.CapabilityName {
			continue
		}
		for _, op := range c.Operations {
			names = append(names, c.Name+"_"+op.Name)
		}
	}
	return names
}
