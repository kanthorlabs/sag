package depsecret

import "testing"

func TestSecretName(t *testing.T) {
	got := SecretName("bastion")
	want := "sag-dep-bastion.sso"
	if got != want {
		t.Fatalf("SecretName(%q) = %q; want %q", "bastion", got, want)
	}
}

func TestParseName(t *testing.T) {
	name, ok := ParseName("sag-dep-bastion.sso")
	if !ok {
		t.Fatal("ParseName returned ok=false for valid name")
	}
	if name != "bastion" {
		t.Fatalf("ParseName returned %q; want %q", name, "bastion")
	}
}

func TestParseNameNonMatching(t *testing.T) {
	cases := []string{
		"other-secret",
		"sag-dep-.sso",
		"sag-dep-bastion",
		"",
	}
	for _, c := range cases {
		if _, ok := ParseName(c); ok {
			t.Errorf("ParseName(%q) returned ok=true; want false", c)
		}
	}
}
