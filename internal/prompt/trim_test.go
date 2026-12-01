package prompt

import (
	"testing"
)

func TestTrimSecretBytes(t *testing.T) {
	cases := []struct {
		name  string
		input []byte
		want  []byte
	}{
		{"leading space", []byte(" value"), []byte("value")},
		{"trailing space", []byte("value "), []byte("value")},
		{"leading and trailing spaces", []byte("  value  "), []byte("value")},
		{"leading tab", []byte("\tvalue"), []byte("value")},
		{"trailing tab", []byte("value\t"), []byte("value")},
		{"trailing newline", []byte("value\n"), []byte("value")},
		{"trailing crlf", []byte("value\r\n"), []byte("value")},
		{"inner space kept", []byte("  hello world  "), []byte("hello world")},
		{"whitespace only", []byte("  \t\n  "), []byte("")},
		{"empty", []byte{}, []byte{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := TrimSecretBytes(tc.input)
			if string(got) != string(tc.want) {
				t.Fatalf("TrimSecretBytes(%q) = %q; want %q", tc.input, got, tc.want)
			}
		})
	}
}

func TestTrimAnswerLine(t *testing.T) {
	cases := []struct {
		name  string
		input string
		want  string
	}{
		{"leading space", " yes", "yes"},
		{"trailing space", "yes ", "yes"},
		{"leading and trailing spaces", "  yes  ", "yes"},
		{"leading tab", "\tyes", "yes"},
		{"trailing tab", "yes\t", "yes"},
		{"trailing newline", "yes\n", "yes"},
		{"trailing crlf", "yes\r\n", "yes"},
		{"inner space kept", "  hello world  ", "hello world"},
		{"whitespace only", "  \t\n  ", ""},
		{"empty", "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := TrimAnswerLine(tc.input)
			if got != tc.want {
				t.Fatalf("TrimAnswerLine(%q) = %q; want %q", tc.input, got, tc.want)
			}
		})
	}
}
