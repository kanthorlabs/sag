package service

import (
	"github.com/kanthorlabs/sag/internal/instance"
	"github.com/kanthorlabs/sag/internal/podman"
)

type Config struct {
	Instance instance.Names
	Podman   podman.Command
	CfgDir   string
	UID      string
	Home     string
	BinPath  string
	Image    string
}

func (c Config) resolveInstance() instance.Names {
	if c.Instance.Name == "" {
		return instance.Default()
	}
	return c.Instance
}

func (c Config) ResolveInstance() instance.Names {
	return c.resolveInstance()
}

func (c Config) runImage() string {
	if img := c.resolveInstance().Image; img != "" {
		return img
	}
	return c.Image
}
