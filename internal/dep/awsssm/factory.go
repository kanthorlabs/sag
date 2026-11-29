package awsssm

import (
	"errors"

	"github.com/kanthorlabs/sag/internal/core"
)

const Kind = "aws-ssm"

func init() {
	core.RegisterDep(Factory{})
}

type Factory struct{}

func (Factory) Kind() string { return Kind }

func (Factory) Open(_ core.DependencyConfig, _ core.DialFunc) (core.Dependency, error) {
	return nil, errors.New("aws-ssm: runtime not implemented in this layer")
}
