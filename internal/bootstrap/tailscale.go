package bootstrap

import (
	"context"
	"errors"
	"fmt"

	"github.com/kanthorlabs/sag/internal/instance"
	"github.com/kanthorlabs/sag/internal/stepline"
	"github.com/kanthorlabs/sag/internal/tailscale"
)

func (d Deps) stepTailscale(ctx context.Context, s *State) error {
	if !s.TailscaleState.Planned {
		return nil
	}
	if s.TailscaleState.SkipReason != "" {
		s.Out.Line(stepline.StatusSkip, "tailscale", s.TailscaleState.SkipReason+"; loopback only")
		return nil
	}
	cmd, found := tailscale.LookupCommand()
	if !found {
		return errors.New("tailscale: command not found at step 13")
	}
	username := ""
	if d.Username != nil {
		username = d.Username()
	}
	hasTerminal := d.HasTerminal != nil && d.HasTerminal()
	ask := func() (bool, error) {
		return d.Asker.YesNo(fmt.Sprintf(`Run "sudo tailscale set --operator=%s" so that SAG serves on Tailscale? [y/N] `, username))
	}
	if err := tailscale.EnsureOperator(ctx, cmd, username, hasTerminal, ask, s.Out); err != nil {
		if errors.Is(err, tailscale.ErrOperatorSkip) {
			return nil
		}
		return err
	}
	return tailscale.Apply(ctx, s.TailscaleState, cmd, s.Out, s.Instance)
}

func defaultPlanTailscale(
	lookupCmd func() (tailscale.Command, bool),
	detect func(context.Context, tailscale.Command, instance.Names) (tailscale.State, error),
) func(context.Context, *State) error {
	return func(ctx context.Context, s *State) error {
		cmd, found := lookupCmd()
		if !found {
			s.TailscaleState = tailscale.State{Planned: true, SkipReason: tailscale.SkipCommandAbsent}
			return nil
		}
		state, err := detect(ctx, cmd, s.Instance)
		if err != nil {
			return err
		}
		if state.SkipReason == tailscale.SkipDown {
			s.TailscaleState.SkipReason = tailscale.SkipDown
			s.TailscaleState.Planned = true
			return nil
		}
		if state.SkipReason != "" {
			s.TailscaleState = tailscale.State{Planned: true, SkipReason: state.SkipReason}
			return nil
		}
		port := s.Instance.PortStr()
		if state.OtherTarget {
			s.Out.Line(stepline.StatusFail, "tailscale", "TCP "+port+" serves another target")
			return errors.New("tailscale: TCP " + port + " serves another target")
		}
		if state.FunnelActive {
			s.Out.Line(stepline.StatusFail, "tailscale", "funnel is on for port "+port)
			return errors.New("tailscale: funnel is on for port " + port)
		}
		s.TailscaleState = state
		s.TailscaleState.Planned = true
		return nil
	}
}
