package config

type Storage struct {
	AWS          StorageAWS
	DefaultGroup string
	Groups       map[string]Group
}

type StorageAWS struct {
	Region      string
	Credentials SecretRef
	Profile     string
}

type Group struct {
	Backend  string
	Item     string
	Writable bool
}
