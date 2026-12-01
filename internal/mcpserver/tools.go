package mcpserver

import "github.com/kanthorlabs/sag/internal/sql"

func ToolNames() []string {
	return []string{
		ListResourcesName,
		sql.CapabilityName + "_" + sql.OperationListTables,
		sql.CapabilityName + "_" + sql.OperationDescribeTable,
		sql.CapabilityName + "_" + sql.OperationQuery,
	}
}
