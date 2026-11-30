//go:build e2e

package awsssm_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"go.uber.org/goleak"

	awsssmsdk "github.com/aws/aws-sdk-go-v2/service/ssm"

	pgadapter "github.com/kanthorlabs/sag/internal/adapter/postgres"
	"github.com/kanthorlabs/sag/internal/core"
	"github.com/kanthorlabs/sag/internal/dep/awsssm"
	"github.com/kanthorlabs/sag/internal/dep/ssm"
	"github.com/kanthorlabs/sag/internal/dep/ssm/ssmfake"
	"github.com/kanthorlabs/sag/internal/secret"
	"github.com/kanthorlabs/sag/internal/secret/awssso"
	"github.com/kanthorlabs/sag/internal/sql"
)

const (
	testPGContainerName  = "sag-test-ac16-pg"
	testPGContainerLabel = "sag.devx-e2e=1"
	testPGImage          = "docker.io/library/postgres:16-alpine"
	testPGReadyTimeout   = 30 * time.Second
	testPGDatabase       = "postgres"
	testPGUser           = "postgres"
	testPGPassword       = "testpassword"
)

type pgProxyAgent struct {
	agent  *ssmfake.Agent
	pgAddr string

	mu     sync.Mutex
	pgConn net.Conn
	seqOut int64
}

func newPgProxyAgent(pgAddr string) *pgProxyAgent {
	p := &pgProxyAgent{pgAddr: pgAddr, seqOut: ssmfake.FirstDataSequenceNumber}
	p.agent = ssmfake.NewAgent(ssmfake.AgentConfig{
		OnData: func(payload []byte) []byte {
			p.mu.Lock()
			if p.pgConn == nil {
				conn, err := net.DialTimeout("tcp", p.pgAddr, 5*time.Second)
				if err != nil {
					p.mu.Unlock()
					return nil
				}
				p.pgConn = conn
				go p.readLoop()
			}
			pgConn := p.pgConn
			p.mu.Unlock()
			_, _ = pgConn.Write(payload)
			return nil
		},
	})
	return p
}

func (p *pgProxyAgent) readLoop() {
	buf := make([]byte, 32*1024)
	ctx := context.Background()
	for {
		p.mu.Lock()
		conn := p.pgConn
		p.mu.Unlock()
		if conn == nil {
			return
		}
		n, err := conn.Read(buf)
		if n > 0 {
			payload := make([]byte, n)
			copy(payload, buf[:n])
			p.mu.Lock()
			seq := p.seqOut
			p.seqOut++
			p.mu.Unlock()
			var id [16]byte
			id[0] = byte(seq & 0xff)
			id[1] = byte((seq >> 8) & 0xff)
			_ = p.agent.SendOutputWithID(ctx, seq, 0, id, payload)
		}
		if err != nil {
			_ = p.agent.SendFlag(ctx, ssmfake.FlagTerminateSession)
			return
		}
	}
}

func (p *pgProxyAgent) Start() *httptest.Server {
	return p.agent.Start()
}

func (p *pgProxyAgent) Close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.pgConn != nil {
		_ = p.pgConn.Close()
		p.pgConn = nil
	}
}

type injectStarter struct {
	wsURL string
}

func (s *injectStarter) StartSession(_ context.Context, _ *awsssmsdk.StartSessionInput, _ ...func(*awsssmsdk.Options)) (*awsssmsdk.StartSessionOutput, error) {
	url := s.wsURL
	tok := "test-token"
	return &awsssmsdk.StartSessionOutput{
		StreamUrl:  &url,
		TokenValue: &tok,
	}, nil
}

func runPodman(args ...string) (string, error) {
	var out bytes.Buffer
	cmd := exec.Command("podman", args...)
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("podman %s: %w: %s", strings.Join(args, " "), err, out.String())
	}
	return strings.TrimSpace(out.String()), nil
}

func waitPGReady(t *testing.T, host, port string) {
	t.Helper()
	dsn := fmt.Sprintf("postgres://%s:%s@%s:%s/%s", testPGUser, testPGPassword, host, port, testPGDatabase)
	deadline := time.Now().Add(testPGReadyTimeout)
	for {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		conn, err := pgx.Connect(ctx, dsn)
		cancel()
		if err == nil {
			_ = conn.Close(context.Background())
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("postgres not ready after %s: %v", testPGReadyTimeout, err)
		}
		time.Sleep(500 * time.Millisecond)
	}
}

func TestPostgresQueryThroughFakeSSMAgent(t *testing.T) {
	t.Cleanup(func() {
		goleak.VerifyNone(t,
			goleak.IgnoreTopFunction("github.com/coder/websocket.(*Conn).reader"),
			goleak.IgnoreTopFunction("github.com/coder/websocket.(*Conn).writeLoop"),
		)
	})

	_, _ = runPodman("rm", "-f", testPGContainerName)

	_, err := runPodman("run", "-d",
		"--name", testPGContainerName,
		"--label", testPGContainerLabel,
		"-p", "127.0.0.1::5432",
		"-e", "POSTGRES_PASSWORD="+testPGPassword,
		"--rm",
		testPGImage,
	)
	if err != nil {
		t.Fatalf("start postgres container: %v", err)
	}
	t.Cleanup(func() { _, _ = runPodman("rm", "-f", testPGContainerName) })

	portOut, err := runPodman("port", testPGContainerName, "5432")
	if err != nil {
		t.Fatalf("get postgres port: %v", err)
	}

	pgHost := "127.0.0.1"
	pgPort := ""
	scanner := bufio.NewScanner(strings.NewReader(portOut))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if _, port, e := net.SplitHostPort(line); e == nil {
			pgPort = port
			break
		}
	}
	if pgPort == "" {
		t.Fatalf("could not parse postgres port from %q", portOut)
	}

	pgAddr := net.JoinHostPort(pgHost, pgPort)
	waitPGReady(t, pgHost, pgPort)

	proxy := newPgProxyAgent(pgAddr)
	proxySrv := proxy.Start()
	t.Cleanup(func() {
		proxy.Close()
		proxySrv.Close()
	})

	proxyWSURL := "ws" + strings.TrimPrefix(proxySrv.URL, "http")

	ssoSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		resp := map[string]any{
			"roleCredentials": map[string]any{
				"accessKeyId":     "AKIATEST",
				"secretAccessKey": "secrettest",
				"sessionToken":    "sesstest",
				"expiration":      time.Now().Add(time.Hour).UnixMilli(),
			},
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(resp)
	}))
	t.Cleanup(ssoSrv.Close)

	ssoSec := awssso.SSOSecret{
		AccessToken: "valid-tok",
		ExpiresAt:   time.Now().Add(time.Hour).UTC().Format(time.RFC3339),
		Region:      "us-east-1",
		AccountId:   "123456789012",
		RoleName:    "ReadOnly",
	}
	endpts := awssso.SSOEndpointOptions{
		SSOBaseEndpoint: ssoSrv.URL,
	}

	starter := &injectStarter{wsURL: proxyWSURL}

	cfg := core.DependencyConfig{
		"name":         "bastion",
		"target":       "i-0test",
		"region":       "us-east-1",
		"ssoSecret":    ssoSec,
		"ssoEndpoints": endpts,
		"starterFn": func(key, sec, tok string) ssm.SessionStarter {
			return starter
		},
	}

	dep, err := awsssm.Factory{}.Open(cfg, nil)
	if err != nil {
		t.Fatalf("Open dep: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	if err := dep.Start(ctx); err != nil {
		t.Fatalf("dep.Start: %v", err)
	}
	defer dep.Stop()

	dsn := fmt.Sprintf("postgres://%s:%s@db.vpc-only.invalid:5432/%s", testPGUser, testPGPassword, testPGDatabase)

	resCfg := core.ResourceConfig{
		Name:           "orders",
		Kind:           pgadapter.Kind,
		TLS:            core.TLSDisable,
		PoolSize:       1,
		ConnectTimeout: 10 * time.Second,
		Dial:           dep.DialContext,
	}

	res, err := pgadapter.Adapter{}.Open(ctx, resCfg, secret.NewCredential("sag-orders", []byte(dsn)))
	if err != nil {
		t.Fatalf("adapter.Open: %v", err)
	}
	defer res.Close()

	raw, _ := json.Marshal(map[string]string{"resource": "orders", "sql": "SELECT 1"})
	qCtx, qCancel := context.WithTimeout(ctx, 15*time.Second)
	defer qCancel()
	out, err := res.Execute(qCtx, sql.CapabilityName, sql.OperationQuery, raw, core.Limits{MaxRows: 1, Timeout: 15 * time.Second, IdleTimeout: 15 * time.Second})
	if err != nil {
		t.Fatalf("Execute SELECT 1: %v", err)
	}
	if len(out.Rows) != 1 || len(out.Rows[0]) != 1 {
		t.Fatalf("SELECT 1 result shape unexpected: %+v", out.Rows)
	}
	if fmt.Sprint(out.Rows[0][0]) != "1" {
		t.Errorf("SELECT 1 = %v; want 1", out.Rows[0][0])
	}
}
