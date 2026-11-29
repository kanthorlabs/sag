package cloud

type Provider interface {
	Name() string
	InPATH(pathEnv string) bool
	Supported() bool
	SSOProfiles(configPath string) ([]string, error)
}
