package agentsetup

import _ "embed"

//go:embed assets/skill/SKILL.md
var skillMD []byte

//go:embed assets/pi/sag-guard.ts
var sagGuardTS []byte

//go:embed assets/pi/sag-login.ts
var sagLoginTS []byte
