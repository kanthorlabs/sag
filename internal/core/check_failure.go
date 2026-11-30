package core

const (
	CheckStageDial           = "dial"
	CheckStageTLS            = "tls"
	CheckStageAuthentication = "authentication"
	CheckStageDatabase       = "database"
	CheckStageTimeout        = "timeout"
	CheckStageServer         = "server"
	CheckStageDependency     = "dependency"
)

type CheckFailure struct {
	Stage    string
	SQLState string
	Detail   string
}

func (e *CheckFailure) Error() string {
	return "credential check: " + e.Detail
}
