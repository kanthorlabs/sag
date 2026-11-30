package daemon

import (
	"github.com/kanthorlabs/sag/internal/config"
	"github.com/kanthorlabs/sag/internal/depstatus"
)

func depSourceFor(cfg *config.Config, sup *DepSupervisor) depstatus.Source {
	if len(cfg.Dependencies) == 0 {
		return nil
	}
	return sup
}
