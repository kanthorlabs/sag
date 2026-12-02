package core

import (
	"testing"
)

func TestLookupGrantKnown(t *testing.T) {
	g, ok := LookupGrant("explain-analyze")
	if !ok {
		t.Fatal("LookupGrant(explain-analyze) = false; want true")
	}
	if g.Name != "explain-analyze" || g.Capability != "sql" {
		t.Fatalf("grant = %+v; want explain-analyze/sql", g)
	}
	if len(g.Kinds) == 0 {
		t.Fatal("Kinds must not be empty")
	}
}

func TestLookupGrantUnknown(t *testing.T) {
	if _, ok := LookupGrant("no-such-grant"); ok {
		t.Fatal("LookupGrant(no-such-grant) = true; want false")
	}
}

func TestAllGrantsReturnsClone(t *testing.T) {
	a := AllGrants()
	b := AllGrants()
	if len(a) == 0 {
		t.Fatal("AllGrants must not be empty")
	}
	a[0].Name = "mutated"
	if b[0].Name == "mutated" {
		t.Fatal("AllGrants must return an independent slice")
	}
}
