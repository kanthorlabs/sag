package depstatus

import (
	"context"
	"errors"
)

const (
	StateStarting      = "starting"
	StateReady         = "ready"
	StateReconnecting  = "reconnecting"
	StateLoginRequired = "login_required"
	StateStopped       = "stopped"
)

const (
	ErrorSessionEnded         = "session_ended"
	ErrorRenewalFailed        = "renewal_failed"
	ErrorSSMAccessDenied      = "ssm_access_denied"
	ErrorSSMTargetUnreachable = "ssm_target_unreachable"
	ErrorStartFailed          = "start_failed"
)

var ErrNotFound = errors.New("not found")

var ErrLoginRequired = errors.New(StateLoginRequired)

const LoginCommand = "sag credential refresh --expired"

type Entry struct {
	Name                        string `json:"name"`
	Kind                        string `json:"kind"`
	State                       string `json:"state"`
	AccessTokenExpiresAt        string `json:"access_token_expires_at"`
	RoleCredentialsExpiresAt    string `json:"role_credentials_expires_at"`
	ClientRegistrationExpiresAt string `json:"client_registration_expires_at"`
	LastError                   string `json:"last_error"`
	LoginCommand                string `json:"login_command"`
}

type Source interface {
	Entries() []Entry
	Refresh(ctx context.Context, name string) (Entry, error)
}
