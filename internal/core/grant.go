package core

import "slices"

type Grant struct {
	Name       string
	Capability string
	Kinds      []string
	Summary    string
}

var catalog = []Grant{
	{
		Name:       "explain-analyze",
		Capability: "sql",
		Kinds:      []string{"postgres"},
		Summary:    "EXPLAIN with ANALYZE, BUFFERS, TIMING, SUMMARY; runs the query inside the read-only transaction under statement_timeout",
	},
}

func LookupGrant(name string) (Grant, bool) {
	for _, g := range catalog {
		if g.Name == name {
			return g, true
		}
	}
	return Grant{}, false
}

func AllGrants() []Grant {
	return slices.Clone(catalog)
}
