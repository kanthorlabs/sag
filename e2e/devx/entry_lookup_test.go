//go:build devxe2e

package devx_test

func findEntryByName(entries []map[string]any, name string) map[string]any {
	for _, e := range entries {
		if n, ok := e["name"].(string); ok && n == name {
			return e
		}
	}
	return nil
}
