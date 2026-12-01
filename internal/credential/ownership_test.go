package credential

import (
	"testing"

	"github.com/kanthorlabs/sag/internal/instance"
)

func TestOwnsSecretUnlabeled(t *testing.T) {
	def := instance.Default()
	other := instance.Names{Name: "prod"}

	if !ownsSecret(nil, def) {
		t.Error("unlabeled secret: default instance must own it")
	}
	if ownsSecret(nil, other) {
		t.Error("unlabeled secret: non-default instance must not own it")
	}
}

func TestOwnsSecretLabeled(t *testing.T) {
	inst := instance.Names{Name: "prod"}

	if !ownsSecret(map[string]string{"sag.instance": "prod"}, inst) {
		t.Error("label matches: instance must own it")
	}
	if ownsSecret(map[string]string{"sag.instance": "dev"}, inst) {
		t.Error("label differs: instance must not own it")
	}
}
