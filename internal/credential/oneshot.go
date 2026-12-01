package credential

import (
	"context"

	"github.com/kanthorlabs/sag/internal/deploy"
	"github.com/kanthorlabs/sag/internal/instance"
	"github.com/kanthorlabs/sag/internal/podman"
)

func revokeOneShot(ctx context.Context, name string, pm podman.Command, image string, names instance.Names, sagYAML string) error {
	p := deploy.DefaultFlags.Product
	masterKeySecret := p.Secret(names.MasterKeySecret(), names.MasterKeySecret(), "")
	stateVol := p.StateVolume(names.Volume())

	args := []string{"run", "--rm"}
	args = append(args, p.SecurityArgs()...)
	args = append(args, "-v", p.ConfigVolume(sagYAML))
	args = append(args, "-v", stateVol)
	args = append(args, "--secret", masterKeySecret)
	args = append(args, image)
	args = append(args, "extension", "revoke", name)

	_, err := pm.Run(ctx, nil, args...)
	return err
}
