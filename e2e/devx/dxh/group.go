package dxh

import "context"

const TestImage = "localhost/sag:devx-e2e"

func GroupSetupImage(ctx context.Context, r Runner) error {
	_, err := r.Output(ctx, "podman", "tag", TestImage, "docker.io/kanthorlabs/sag:main")
	return err
}
