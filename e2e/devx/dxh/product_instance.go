package dxh

import "github.com/kanthorlabs/sag/internal/instance"

const ProductInstanceName = "sag-e2e-product"

func ProductInstanceNames(port int) instance.Names {
	return instance.Names{Name: ProductInstanceName, Port: port, Image: TestImage}
}
