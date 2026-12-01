package credential

import "github.com/kanthorlabs/sag/internal/instance"

func ownsSecret(labels map[string]string, inst instance.Names) bool {
	v, ok := labels["sag.instance"]
	if !ok {
		return inst.Name == instance.DefaultName
	}
	return v == inst.Name
}
