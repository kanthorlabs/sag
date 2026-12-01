package bootstrap

import (
	"context"
	"fmt"

	"github.com/kanthorlabs/sag/internal/instance"
	"github.com/kanthorlabs/sag/internal/portcheck"
	"github.com/kanthorlabs/sag/internal/stepline"
)

func defaultPlanPort(
	check func(context.Context, string, instance.Names) (portcheck.Holder, error),
) func(context.Context, *State) error {
	return func(ctx context.Context, s *State) error {
		h, err := check(ctx, s.PodmanPath, s.Instance)
		if err != nil {
			return err
		}
		port := s.Instance.PortStr()
		switch h.Kind {
		case portcheck.HolderNone:
			return nil
		case portcheck.HolderSAG:
			if s.PortHolder.Kind != portcheck.HolderSAG {
				s.Out.Line(stepline.StatusOK, "port-"+port, "")
			}
			s.PortHolder = h
			return nil
		case portcheck.HolderContainer:
			s.Out.Line(stepline.StatusFail, "port", port+" held by container "+h.Name)
			s.PortHolder = h
			return fmt.Errorf("port %s held by container %s", port, h.Name)
		case portcheck.HolderProcess:
			s.Out.Line(stepline.StatusFail, "port", port+" held by "+h.Name)
			s.PortHolder = h
			return fmt.Errorf("port %s held by %s", port, h.Name)
		default:
			return nil
		}
	}
}
