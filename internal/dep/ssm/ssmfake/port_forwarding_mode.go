package ssmfake

import (
	"strconv"
	"strings"
)

const muxSupportedClientVersion = "1.1.70"

func SelectsMuxPortForwarding(clientVersion string) bool {
	return compareVersion(clientVersion, muxSupportedClientVersion) >= 0
}

func compareVersion(a, b string) int {
	av := strings.Split(a, ".")
	bv := strings.Split(b, ".")
	for i := 0; i < max(len(av), len(bv)); i++ {
		x, y := versionPart(av, i), versionPart(bv, i)
		if x != y {
			if x < y {
				return -1
			}
			return 1
		}
	}
	return 0
}

func versionPart(parts []string, i int) int {
	if i >= len(parts) {
		return 0
	}
	n, err := strconv.Atoi(parts[i])
	if err != nil {
		return -1
	}
	return n
}
