//go:build integration

package awssm_test

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"testing"
	"time"

	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/kanthorlabs/sag/internal/secret"
	"github.com/kanthorlabs/sag/internal/secret/awssm"
)

const (
	lsRegion    = "us-east-1"
	lsAccessKey = "test"
	lsSecretKey = "test"
	lsReadyWait = 90 * time.Second
	lsImage     = "docker.io/localstack/localstack@sha256:b279c01f4cfb8f985a482e4014cabc1e2697b9d7a6c8c8db2e40f4d9f93687c7"
)

func TestAWSGroupStorage(t *testing.T) {
	if os.Getenv("AWS_ENDPOINT_URL_SECRETS_MANAGER") == "" {
		startIntegrationLocalStack(t)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	cfg, err := awsconfig.LoadDefaultConfig(ctx)
	if err != nil {
		t.Fatalf("LoadDefaultConfig: %v", err)
	}
	b := awssm.New(cfg)

	const item = "sag-test-sg-integration-awssm"
	const group = "test"
	labels := map[string]string{"sag.group": group}

	t.Cleanup(func() {
		cleanCtx := context.Background()
		b.Delete(cleanCtx, item)
	})

	b.Delete(ctx, item)

	if err := b.InitGroup(ctx, item, labels); err != nil {
		t.Fatalf("InitGroup: %v", err)
	}

	blob, token, err := b.ReadGroup(ctx, item)
	if err != nil {
		t.Fatalf("ReadGroup: %v", err)
	}
	if string(blob) != "{}" {
		t.Errorf("ReadGroup blob = %q, want {}", blob)
	}
	if token == "" {
		t.Fatal("ReadGroup token is empty")
	}

	newBlob := []byte(`{"orders.conn":"postgres://localhost/orders"}`)
	if err := b.WriteGroup(ctx, item, token, newBlob, labels); err != nil {
		t.Fatalf("WriteGroup: %v", err)
	}

	blob2, token2, err := b.ReadGroup(ctx, item)
	if err != nil {
		t.Fatalf("ReadGroup after write: %v", err)
	}
	if string(blob2) != string(newBlob) {
		t.Errorf("ReadGroup after write = %q, want %q", blob2, newBlob)
	}
	if token2 == token {
		t.Error("token must change after WriteGroup")
	}

	staleErr := b.WriteGroup(ctx, item, token, []byte(`{"stale":"v"}`), labels)
	if !errors.Is(staleErr, secret.ErrConflict) {
		t.Errorf("WriteGroup with old token: want ErrConflict, got %v", staleErr)
	}

	blob3, _, err := b.ReadGroup(ctx, item)
	if err != nil {
		t.Fatalf("ReadGroup after conflict: %v", err)
	}
	if string(blob3) != string(newBlob) {
		t.Errorf("value changed after ErrConflict: got %q, want %q", blob3, newBlob)
	}

	if err := b.InitGroup(ctx, item, labels); err != nil {
		t.Fatalf("second InitGroup must return nil: %v", err)
	}

	meta, err := b.Metadata(ctx, item)
	if err != nil {
		t.Fatalf("Metadata: %v", err)
	}
	if meta.Labels["sag.group"] != group {
		t.Errorf("tag sag.group = %q after WriteGroup, want %q", meta.Labels["sag.group"], group)
	}
	if len(meta.Labels) != 1 {
		t.Errorf("got %d tags, want 1 (only sag.group)", len(meta.Labels))
	}
}

func startIntegrationLocalStack(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("podman"); err != nil {
		t.Skip("podman not in PATH and AWS_ENDPOINT_URL_SECRETS_MANAGER not set; skipping")
	}

	b := make([]byte, 4)
	if _, err := rand.Read(b); err != nil {
		t.Fatalf("rand: %v", err)
	}
	name := "sag-test-sg-localstack-" + hex.EncodeToString(b)

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("find free port: %v", err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	listener.Close()

	publish := fmt.Sprintf("127.0.0.1:%d:4566", port)
	out, err := exec.Command("podman", "run", "--detach", "--rm",
		"--name", name,
		"--publish", publish,
		"--env", "SERVICES=secretsmanager",
		"--env", "DEFAULT_REGION="+lsRegion,
		"--env", "AWS_DEFAULT_REGION="+lsRegion,
		lsImage,
	).CombinedOutput()
	if err != nil {
		t.Fatalf("start LocalStack %s: %v\n%s", name, err, out)
	}
	t.Cleanup(func() {
		exec.Command("podman", "stop", name).Run()
	})

	endpoint := fmt.Sprintf("http://127.0.0.1:%d", port)
	if err := waitLocalStackIntegration(endpoint); err != nil {
		t.Fatalf("LocalStack not ready: %v", err)
	}

	t.Setenv("AWS_ENDPOINT_URL_SECRETS_MANAGER", endpoint)
	t.Setenv("AWS_ACCESS_KEY_ID", lsAccessKey)
	t.Setenv("AWS_SECRET_ACCESS_KEY", lsSecretKey)
	t.Setenv("AWS_REGION", lsRegion)
	t.Setenv("AWS_CONFIG_FILE", os.DevNull)
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", os.DevNull)
}

func waitLocalStackIntegration(endpoint string) error {
	healthURL := endpoint + "/_localstack/health"
	deadline := time.Now().Add(lsReadyWait)
	for {
		resp, err := http.Get(healthURL)
		if err == nil {
			var body struct {
				Services map[string]string `json:"services"`
			}
			if jsonErr := json.NewDecoder(resp.Body).Decode(&body); jsonErr == nil {
				resp.Body.Close()
				if body.Services["secretsmanager"] == "available" {
					return nil
				}
			} else {
				resp.Body.Close()
			}
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("LocalStack not ready after %s", lsReadyWait)
		}
		time.Sleep(500 * time.Millisecond)
	}
}
