package depsecret

import "strings"

const prefix = "sag-dep-"
const suffix = ".sso"

func SecretName(name string) string {
	return prefix + name + suffix
}

func ParseName(secretName string) (string, bool) {
	if !strings.HasPrefix(secretName, prefix) || !strings.HasSuffix(secretName, suffix) {
		return "", false
	}
	inner := secretName[len(prefix) : len(secretName)-len(suffix)]
	if inner == "" {
		return "", false
	}
	return inner, true
}
