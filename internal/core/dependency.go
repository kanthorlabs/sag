package core

import (
	"context"
	"net"
)

type DialFunc func(ctx context.Context, network, addr string) (net.Conn, error)

type Dependency interface {
	Kind() string
	Start(ctx context.Context) error
	Health(ctx context.Context) error
	Stop()
	DialContext(ctx context.Context, network, addr string) (net.Conn, error)
}

type Refresher interface {
	Refresh(ctx context.Context) error
}

type DependencyConfig map[string]any

type DependencyFactory interface {
	Kind() string
	Open(cfg DependencyConfig, upstream DialFunc) (Dependency, error)
}
