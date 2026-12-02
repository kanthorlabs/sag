package dxh

import "github.com/kanthorlabs/sag/internal/instance"

const ProductInstanceName = "sag-e2e-product"

func ProductInstanceNames(port int) instance.Names {
	return instance.Names{Name: ProductInstanceName, Port: port, Image: TestImage}
}

func ProductInstanceCleanup(names instance.Names) [][]string {
	return [][]string{
		{"rm", "-f", "--volumes", names.Container()},
		{"volume", "rm", "-f", names.Volume()},
		{"secret", "rm", names.MasterKeySecret()},
		{"secret", "rm", names.TLSCertSecret()},
		{"secret", "rm", names.TLSKeySecret()},
	}
}
