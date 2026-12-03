package cli

import (
	"encoding/json"

	"github.com/kanthorlabs/sag/internal/core"
	"github.com/kanthorlabs/sag/internal/secret"
)

type checkPayload struct {
	Value string  `json:"value"`
	TLSCA *string `json:"tls_ca"`
}

func buildCheckPayload(cred secret.Credential, _ core.TLSMode, caPem []byte) ([]byte, error) {
	p := checkPayload{
		Value: string(cred.Reveal()),
	}
	if len(caPem) > 0 {
		s := string(caPem)
		p.TLSCA = &s
	}
	return json.Marshal(p)
}
