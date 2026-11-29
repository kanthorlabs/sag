package awsssm

import (
	"github.com/kanthorlabs/sag/internal/core"
)

const Kind = "aws-ssm"

func init() {
	core.RegisterDep(Factory{})
}

type Factory struct{}

func (Factory) Kind() string { return Kind }

func (Factory) Open(cfg core.DependencyConfig, _ core.DialFunc) (core.Dependency, error) {
	return newDep(cfg)
}
