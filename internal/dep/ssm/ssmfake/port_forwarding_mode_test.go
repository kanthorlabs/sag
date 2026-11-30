package ssmfake

import "testing"

func TestSelectsMuxPortForwarding(t *testing.T) {
	cases := map[string]bool{
		"1.3.0.0":   true,
		"1.2.331.0": true,
		"1.1.70":    true,
		"1.1.70.0":  true,
		"1.1.69":    false,
		"1.1.61.0":  false,
		"1.0.0":     false,
	}
	for version, want := range cases {
		if got := SelectsMuxPortForwarding(version); got != want {
			t.Errorf("SelectsMuxPortForwarding(%q) = %v; want %v", version, got, want)
		}
	}
}
