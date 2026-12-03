package service

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/kanthorlabs/sag/internal/instance"
	"github.com/kanthorlabs/sag/internal/podman"
	"github.com/kanthorlabs/sag/internal/stepline"
)

func checkContainer(ctx context.Context, pm podman.Command, out stepline.Writer, names instance.Names) error {
	raw, err := pm.Run(ctx, nil, "container", "inspect", names.Container(), "--format", `{{index .Config.Labels "sag.instance"}}`)
	if err != nil {
		var re *podman.RunError
		if errors.As(err, &re) {
			return nil
		}
		return err
	}
	label := strings.TrimSpace(string(raw))
	if label == "" {
		if names.IsDefault() {
			return nil
		}
		out.Line(stepline.StatusFail, "container", names.Container()+" held by instance sag")
		return fmt.Errorf("container %s held by instance sag", names.Container())
	}
	if label == names.Name {
		return nil
	}
	out.Line(stepline.StatusFail, "container", names.Container()+" held by instance "+label)
	return fmt.Errorf("container %s held by instance %s", names.Container(), label)
}

func checkVolume(ctx context.Context, pm podman.Command, out stepline.Writer, names instance.Names) error {
	raw, err := pm.Run(ctx, nil, "volume", "inspect", names.Volume(), "--format", `{{index .Labels "sag.instance"}}`)
	if err != nil {
		var re *podman.RunError
		if errors.As(err, &re) {
			return nil
		}
		return err
	}
	label := strings.TrimSpace(string(raw))
	if label == "" {
		if names.IsDefault() {
			return nil
		}
		out.Line(stepline.StatusFail, "volume", names.Volume()+" held by instance sag")
		return fmt.Errorf("volume %s held by instance sag", names.Volume())
	}
	if label == names.Name {
		return nil
	}
	out.Line(stepline.StatusFail, "volume", names.Volume()+" held by instance "+label)
	return fmt.Errorf("volume %s held by instance %s", names.Volume(), label)
}

func ensureVolume(ctx context.Context, pm podman.Command, names instance.Names) error {
	if names.IsDefault() {
		return nil
	}
	_, err := pm.Run(ctx, nil, "volume", "inspect", names.Volume())
	if err == nil {
		return nil
	}
	var re *podman.RunError
	if !errors.As(err, &re) {
		return err
	}
	_, err = pm.Run(ctx, nil, "volume", "create", "--label", names.Label(), names.Volume())
	return err
}
