package config

import "testing"

func TestStorageAWSProfileAndCredentialsMutuallyExclusive(t *testing.T) {
	mustReject(t, minimal+`storage:
  aws:
    region: us-east-1
    profile: my-profile
    credentials: secret:aws-creds
`, "storage.aws.profile: cannot be set together with storage.aws.credentials")
}

func TestStorageAWSProfileOnly(t *testing.T) {
	cfg := mustParse(t, minimal+`storage:
  aws:
    region: us-east-1
    profile: my-profile
`)
	if cfg.Storage.AWS.Profile != "my-profile" {
		t.Fatalf("storage.aws.profile = %q; want my-profile", cfg.Storage.AWS.Profile)
	}
	if cfg.Storage.AWS.Credentials != "" {
		t.Fatalf("storage.aws.credentials = %q; want empty", cfg.Storage.AWS.Credentials)
	}
}

func TestStorageAWSCredentialsOnly(t *testing.T) {
	cfg := mustParse(t, minimal+`storage:
  aws:
    region: us-east-1
    credentials: secret:aws-creds
`)
	if cfg.Storage.AWS.Credentials != "aws-creds" {
		t.Fatalf("storage.aws.credentials = %q; want aws-creds", cfg.Storage.AWS.Credentials)
	}
	if cfg.Storage.AWS.Profile != "" {
		t.Fatalf("storage.aws.profile = %q; want empty", cfg.Storage.AWS.Profile)
	}
}
