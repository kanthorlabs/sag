package bootstrap

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/kanthorlabs/sag/internal/agentsetup"
	"github.com/kanthorlabs/sag/internal/config"
	"github.com/kanthorlabs/sag/internal/endpointcert"
	"github.com/kanthorlabs/sag/internal/hoststate"
	"github.com/kanthorlabs/sag/internal/instance"
	"github.com/kanthorlabs/sag/internal/podman"
	"github.com/kanthorlabs/sag/internal/portcheck"
	"github.com/kanthorlabs/sag/internal/prompt"
	"github.com/kanthorlabs/sag/internal/service"
	"github.com/kanthorlabs/sag/internal/stepline"
	"github.com/kanthorlabs/sag/internal/tailscale"
)

type nopPodman struct{}

func (nopPodman) Run(_ context.Context, _ io.Reader, _ ...string) ([]byte, error) {
	return nil, nil
}

type fakeCmd struct{}

func (fakeCmd) Output(_ context.Context, _ ...string) ([]byte, error) {
	return nil, nil
}

func (fakeCmd) RunWithSudo(_ context.Context, _ ...string) error {
	return nil
}

func baseDeps(dir string) Deps {
	cfgDir := filepath.Join(dir, "sag")
	out := stepline.New(io.Discard)
	return Deps{
		GOOS:   func() string { return "darwin" },
		GOARCH: func() string { return "arm64" },
		OpenFile: func(path string) error {
			return &fs.PathError{Op: "open", Path: path, Err: fs.ErrNotExist}
		},
		UID:     func() string { return "501" },
		Home:    func() string { return dir },
		SAGPath: func() (string, error) { return "/usr/local/bin/sag", nil },
		ResolvePaths: func() (hoststate.Paths, error) {
			return hoststate.Paths{
				Cfg:         cfgDir,
				SAGYaml:     filepath.Join(cfgDir, "sag.yaml"),
				CAPem:       filepath.Join(cfgDir, "ca.pem"),
				AnswersJSON: filepath.Join(cfgDir, "answers.json"),
				Lock:        filepath.Join(cfgDir, "lock"),
			}, nil
		},
		EnsureCfg: func(p hoststate.Paths) (bool, error) {
			if _, err := os.Stat(p.Cfg); err == nil {
				return false, nil
			}
			return true, os.MkdirAll(p.Cfg, 0o700)
		},
		AcquireLock: func(p hoststate.Paths) (*hoststate.Lock, error) {
			return &hoststate.Lock{}, nil
		},
		ReleaseLock: func(l *hoststate.Lock) error { return nil },
		LoadAnswers: func(p hoststate.Paths) (hoststate.Answers, error) {
			return hoststate.Answers{}, fs.ErrNotExist
		},
		SaveAnswers: func(p hoststate.Paths, a hoststate.Answers) error { return nil },
		FindPodman:  func(stored string) (string, error) { return "/usr/bin/podman", nil },
		PlanDeps: func(_ context.Context, s *State) error {
			if s.PodmanPath == "" {
				s.PodmanPath = "/usr/bin/podman"
			}
			return nil
		},
		PlanTailscale: func(_ context.Context, _ *State) error { return nil },
		PlanPort:      func(_ context.Context, _ *State) error { return nil },
		ResolveYesNo: func(a prompt.Asker, flagValue, stored, question, flagName string) (string, error) {
			if flagValue != "" {
				return flagValue, nil
			}
			if stored != "" {
				return stored, nil
			}
			return "", &prompt.RefusalError{Flag: flagName}
		},
		Asker:     prompt.Asker{},
		PodmanCmd: func(path string) podman.Command { return nopPodman{} },
		ImageRef:  func() string { return "docker.io/kanthorlabs/sag:main" },
		ImageEnsure: func(ctx context.Context, pm podman.Command, ref string, w stepline.Writer) (bool, error) {
			return false, nil
		},
		MasterKey: func(ctx context.Context, pm podman.Command, names instance.Names, w stepline.Writer) (bool, error) {
			return false, nil
		},
		CertEnsure: func(ctx context.Context, pm podman.Command, cfg endpointcert.Config, now time.Time, w stepline.Writer) (bool, error) {
			return false, nil
		},
		SAGYAMLCreate: func(cfgDir string) (bool, error) { return false, nil },
		ApplyAutostart: func(ctx context.Context, cfg service.Config, enable bool, w stepline.Writer) (bool, error) {
			return false, nil
		},
		ServiceRunning: func(ctx context.Context, cfg service.Config) (bool, error) { return true, nil },
		ServiceStart:   func(ctx context.Context, cfg service.Config, w stepline.Writer) error { return nil },
		CheckHealthz:   func(ctx context.Context, cfgDir string, names instance.Names) error { return nil },
		Now:            func() time.Time { return time.Time{} },
		Out:            out,
		Print:          io.Discard,
	}
}

func TestStepOrder(t *testing.T) {
	dir := t.TempDir()
	deps := baseDeps(dir)

	var ranSteps []string
	deps.ImageEnsure = func(ctx context.Context, pm podman.Command, ref string, w stepline.Writer) (bool, error) {
		ranSteps = append(ranSteps, "image")
		return false, nil
	}
	deps.MasterKey = func(ctx context.Context, pm podman.Command, names instance.Names, w stepline.Writer) (bool, error) {
		ranSteps = append(ranSteps, "master-key")
		return false, nil
	}
	deps.CertEnsure = func(ctx context.Context, pm podman.Command, cfg endpointcert.Config, now time.Time, w stepline.Writer) (bool, error) {
		ranSteps = append(ranSteps, "cert")
		return false, nil
	}
	deps.SAGYAMLCreate = func(cfgDir string) (bool, error) {
		ranSteps = append(ranSteps, "sag-yaml")
		return false, nil
	}
	deps.ApplyAutostart = func(ctx context.Context, cfg service.Config, enable bool, w stepline.Writer) (bool, error) {
		ranSteps = append(ranSteps, "autostart")
		return false, nil
	}

	if err := Run(context.Background(), Flags{Autostart: "yes"}, deps); err != nil {
		t.Fatalf("Run: %v", err)
	}

	wantNames := []string{
		"platform-check", "select-pins", "plan", "lock", "plan-again", "deps", "image",
		"master-key", "cert", "sag-yaml", "storage-login", "autostart", "service-start", "tailscale",
		"agent-setup", "print-endpoint",
	}
	built := deps.BuildSteps()
	if len(built) != len(wantNames) {
		t.Fatalf("BuildSteps() len = %d; want %d", len(built), len(wantNames))
	}
	for i, name := range wantNames {
		if built[i].Name != name {
			t.Fatalf("BuildSteps()[%d].Name = %q; want %q", i, built[i].Name, name)
		}
	}

	wantSubOrder := []string{"image", "master-key", "cert", "sag-yaml", "autostart"}
	j := 0
	for _, got := range ranSteps {
		if j < len(wantSubOrder) && got == wantSubOrder[j] {
			j++
		}
	}
	if j != len(wantSubOrder) {
		t.Fatalf("step sub-order: ran %v; want %v in order", ranSteps, wantSubOrder)
	}
}

func TestUnsupportedPlatformExit1(t *testing.T) {
	deps := Deps{
		GOOS:   func() string { return "windows" },
		GOARCH: func() string { return "amd64" },
		Out:    stepline.New(io.Discard),
		Print:  io.Discard,
	}
	steps := deps.BuildSteps()
	s := &State{Out: deps.Out}
	err := steps[0].Run(context.Background(), s)
	if err == nil {
		t.Fatal("step platform-check: want error, got nil")
	}
	if err.Error() != "unsupported platform windows/amd64" {
		t.Fatalf("step platform-check error = %q; want %q", err.Error(), "unsupported platform windows/amd64")
	}
}

func TestExitInPlanLeavesNoCfg(t *testing.T) {
	dir := t.TempDir()
	cfgDir := filepath.Join(dir, "sag")

	deps := baseDeps(dir)
	deps.ResolveYesNo = func(a prompt.Asker, flagValue, stored, question, flagName string) (string, error) {
		return "", &prompt.RefusalError{Flag: flagName}
	}

	err := Run(context.Background(), Flags{}, deps)
	if err == nil {
		t.Fatal("Run: want error, got nil")
	}
	var refusal *prompt.RefusalError
	if !errors.As(err, &refusal) {
		t.Fatalf("Run error type = %T; want *prompt.RefusalError", err)
	}

	if _, statErr := os.Stat(cfgDir); statErr == nil {
		t.Fatalf("cfg dir %s exists after exit in plan; want absent", cfgDir)
	}
}

func TestPlanTwice(t *testing.T) {
	dir := t.TempDir()

	type call struct{ kind string }
	var calls []call

	deps := baseDeps(dir)
	deps.LoadAnswers = func(p hoststate.Paths) (hoststate.Answers, error) {
		calls = append(calls, call{"load"})
		return hoststate.Answers{}, fs.ErrNotExist
	}
	deps.EnsureCfg = func(p hoststate.Paths) (bool, error) {
		calls = append(calls, call{"ensure-cfg"})
		if _, err := os.Stat(p.Cfg); err == nil {
			return false, nil
		}
		return true, os.MkdirAll(p.Cfg, 0o700)
	}
	deps.AcquireLock = func(p hoststate.Paths) (*hoststate.Lock, error) {
		calls = append(calls, call{"lock"})
		return &hoststate.Lock{}, nil
	}
	promptCalls := 0
	deps.ResolveYesNo = func(a prompt.Asker, flagValue, stored, question, flagName string) (string, error) {
		if flagValue != "" {
			return flagValue, nil
		}
		if stored != "" {
			return stored, nil
		}
		promptCalls++
		return "yes", nil
	}

	var outBuf bytes.Buffer
	deps.Out = stepline.New(&outBuf)

	if err := Run(context.Background(), Flags{}, deps); err != nil {
		t.Fatalf("Run: unexpected error: %v", err)
	}

	if promptCalls != 1 {
		t.Fatalf("prompt called %d times; want 1", promptCalls)
	}

	wantOrder := []string{"load", "ensure-cfg", "lock", "load"}
	for i, want := range wantOrder {
		if i >= len(calls) {
			t.Fatalf("calls[%d] missing; want %q", i, want)
		}
		if calls[i].kind != want {
			t.Fatalf("calls[%d] = %q; want %q", i, calls[i].kind, want)
		}
	}
}

func TestSAGConfigTemplate(t *testing.T) {
	dir := t.TempDir()
	created, err := createSAGConfig(dir)
	if err != nil {
		t.Fatalf("createSAGConfig: %v", err)
	}
	if !created {
		t.Fatal("createSAGConfig: want created=true, got false")
	}

	_, err = config.Load(filepath.Join(dir, "sag.yaml"))
	if err != nil {
		t.Fatalf("config.Load after createSAGConfig: %v", err)
	}

	created2, err := createSAGConfig(dir)
	if err != nil {
		t.Fatalf("createSAGConfig (second): %v", err)
	}
	if created2 {
		t.Fatal("createSAGConfig (second): want created=false, got true")
	}
}

func TestSaveAnswersPreservesExistingKeys(t *testing.T) {
	dir := t.TempDir()
	cfgDir := filepath.Join(dir, "sag")

	var saved hoststate.Answers
	deps := baseDeps(dir)
	deps.LoadAnswers = func(p hoststate.Paths) (hoststate.Answers, error) {
		return hoststate.Answers{
			AgentSetup:  map[string]string{"claude-code": "yes"},
			TailscaleIP: "100.64.0.1",
		}, nil
	}
	deps.SaveAnswers = func(p hoststate.Paths, a hoststate.Answers) error {
		saved = a
		return nil
	}
	deps.ResolveYesNo = func(a prompt.Asker, flagValue, stored, question, flagName string) (string, error) {
		return "yes", nil
	}

	if err := Run(context.Background(), Flags{Autostart: "yes"}, deps); err != nil {
		t.Fatalf("Run: %v", err)
	}

	if saved.AgentSetup["claude-code"] != "yes" {
		t.Fatalf("saved.AgentSetup[claude-code] = %q; want %q", saved.AgentSetup["claude-code"], "yes")
	}
	if saved.TailscaleIP != "100.64.0.1" {
		t.Fatalf("saved.TailscaleIP = %q; want %q", saved.TailscaleIP, "100.64.0.1")
	}
	if saved.PodmanPath == "" {
		t.Fatal("saved.PodmanPath is empty; want a path")
	}
	_ = cfgDir
}

func TestSAGConfigMode0644(t *testing.T) {
	dir := t.TempDir()
	oldUmask := syscall.Umask(0o077)
	defer syscall.Umask(oldUmask)

	created, err := createSAGConfig(dir)
	if err != nil {
		t.Fatalf("createSAGConfig: %v", err)
	}
	if !created {
		t.Fatal("createSAGConfig: want created=true")
	}

	info, err := os.Stat(filepath.Join(dir, "sag.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o644 {
		t.Fatalf("sag.yaml mode = %04o; want 0644", info.Mode().Perm())
	}
}

func TestCheckHealthzClientTimeout(t *testing.T) {
	if healthzClientTimeout != 5*time.Second {
		t.Fatalf("healthzClientTimeout = %v; want 5s", healthzClientTimeout)
	}
}

func TestStep12RunsHealthzWhenRunningAndUnchanged(t *testing.T) {
	dir := t.TempDir()
	deps := baseDeps(dir)

	healthzCalled := false
	startCalled := false
	deps.ServiceRunning = func(_ context.Context, _ service.Config) (bool, error) { return true, nil }
	deps.CheckHealthz = func(_ context.Context, _ string, _ instance.Names) error {
		healthzCalled = true
		return nil
	}
	deps.ServiceStart = func(_ context.Context, _ service.Config, _ stepline.Writer) error {
		startCalled = true
		return nil
	}

	if err := Run(context.Background(), Flags{Autostart: "yes"}, deps); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !healthzCalled {
		t.Fatal("CheckHealthz not called when running=true and no changes")
	}
	if startCalled {
		t.Fatal("ServiceStart called when running=true and no changes")
	}
}

func TestStep12RunsStartWhenChanged(t *testing.T) {
	dir := t.TempDir()
	deps := baseDeps(dir)

	deps.ServiceRunning = func(_ context.Context, _ service.Config) (bool, error) { return true, nil }
	deps.MasterKey = func(_ context.Context, _ podman.Command, _ instance.Names, _ stepline.Writer) (bool, error) {
		return true, nil
	}
	healthzCalled := false
	startCalled := false
	deps.CheckHealthz = func(_ context.Context, _ string, _ instance.Names) error {
		healthzCalled = true
		return nil
	}
	deps.ServiceStart = func(_ context.Context, _ service.Config, _ stepline.Writer) error {
		startCalled = true
		return nil
	}

	if err := Run(context.Background(), Flags{Autostart: "yes"}, deps); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !startCalled {
		t.Fatal("ServiceStart not called when changed=true")
	}
	if healthzCalled {
		t.Fatal("CheckHealthz called when changed=true")
	}
}

func TestUID0Refused(t *testing.T) {
	deps := Deps{
		GOOS:   func() string { return "darwin" },
		GOARCH: func() string { return "arm64" },
		OpenFile: func(path string) error {
			return os.ErrNotExist
		},
		UID:     func() string { return "0" },
		Home:    func() string { return "/root" },
		SAGPath: func() (string, error) { return "/usr/local/bin/sag", nil },
		Out:     stepline.New(io.Discard),
		Print:   io.Discard,
	}
	steps := deps.BuildSteps()
	s := &State{Out: deps.Out}
	err := steps[0].Run(context.Background(), s)
	if err == nil {
		t.Fatal("step platform-check: want error for UID 0, got nil")
	}
	if err.Error() != "bootstrap: refused to run as UID 0" {
		t.Fatalf("error = %q; want UID 0 refusal message", err.Error())
	}
}

func TestContainerRefused(t *testing.T) {
	deps := Deps{
		GOOS:   func() string { return "darwin" },
		GOARCH: func() string { return "arm64" },
		OpenFile: func(path string) error {
			if path == "/run/.containerenv" {
				return nil
			}
			return os.ErrNotExist
		},
		UID:     func() string { return "501" },
		Home:    func() string { return "/home/user" },
		SAGPath: func() (string, error) { return "/usr/local/bin/sag", nil },
		Out:     stepline.New(io.Discard),
		Print:   io.Discard,
	}
	steps := deps.BuildSteps()
	s := &State{Out: deps.Out}
	err := steps[0].Run(context.Background(), s)
	if err == nil {
		t.Fatal("step platform-check: want error inside container, got nil")
	}
	if err.Error() != "bootstrap: refused to run inside a container" {
		t.Fatalf("error = %q; want container refusal message", err.Error())
	}
}

func TestPlanTailscaleSkipDownKeepsAddress(t *testing.T) {
	s := &State{
		TailscaleState: tailscale.State{Address: "100.64.0.1"},
		Out:            stepline.New(io.Discard),
	}
	plan := defaultPlanTailscale(
		func() (tailscale.Command, bool) { return fakeCmd{}, true },
		func(_ context.Context, _ tailscale.Command, _ instance.Names) (tailscale.State, error) {
			return tailscale.State{SkipReason: tailscale.SkipDown}, nil
		},
	)
	if err := plan(context.Background(), s); err != nil {
		t.Fatalf("plan: %v", err)
	}
	if s.TailscaleState.Address != "100.64.0.1" {
		t.Fatalf("Address = %q after SkipDown; want preserved %q", s.TailscaleState.Address, "100.64.0.1")
	}
	if s.TailscaleState.SkipReason != tailscale.SkipDown {
		t.Fatalf("SkipReason = %q; want SkipDown", s.TailscaleState.SkipReason)
	}
}

func TestPlanTailscaleOtherSkipClearsAddress(t *testing.T) {
	s := &State{
		TailscaleState: tailscale.State{Address: "100.64.0.1"},
		Out:            stepline.New(io.Discard),
	}
	plan := defaultPlanTailscale(
		func() (tailscale.Command, bool) { return fakeCmd{}, true },
		func(_ context.Context, _ tailscale.Command, _ instance.Names) (tailscale.State, error) {
			return tailscale.State{SkipReason: tailscale.SkipAddressInvalid}, nil
		},
	)
	if err := plan(context.Background(), s); err != nil {
		t.Fatalf("plan: %v", err)
	}
	if s.TailscaleState.Address != "" {
		t.Fatalf("Address = %q after non-down skip; want cleared", s.TailscaleState.Address)
	}
}

func TestPlanPortOneOkLineForTwoCalls(t *testing.T) {
	var buf bytes.Buffer
	s := &State{Out: stepline.New(&buf), Instance: instance.Default()}
	plan := defaultPlanPort(func(_ context.Context, _ string, _ instance.Names) (portcheck.Holder, error) {
		return portcheck.Holder{Kind: portcheck.HolderSAG, Name: "sag"}, nil
	})

	if err := plan(context.Background(), s); err != nil {
		t.Fatalf("first plan: %v", err)
	}
	if err := plan(context.Background(), s); err != nil {
		t.Fatalf("second plan: %v", err)
	}

	out := buf.String()
	count := strings.Count(out, "ok port-8443")
	if count != 1 {
		t.Fatalf("ok port-8443 appears %d times; want exactly 1\noutput: %s", count, out)
	}
}

func TestPlanPortContainerConflict(t *testing.T) {
	var buf bytes.Buffer
	s := &State{Out: stepline.New(&buf), Instance: instance.Default()}
	plan := defaultPlanPort(func(_ context.Context, _ string, _ instance.Names) (portcheck.Holder, error) {
		return portcheck.Holder{Kind: portcheck.HolderContainer, Name: "other"}, nil
	})

	err := plan(context.Background(), s)
	if err == nil {
		t.Fatal("plan: want error for container conflict, got nil")
	}
	wantLine := "fail port 8443 held by container other"
	if !strings.Contains(buf.String(), wantLine) {
		t.Fatalf("output = %q; want %q", buf.String(), wantLine)
	}
}

func TestPlanPortProcessConflict(t *testing.T) {
	var buf bytes.Buffer
	s := &State{Out: stepline.New(&buf), Instance: instance.Default()}
	plan := defaultPlanPort(func(_ context.Context, _ string, _ instance.Names) (portcheck.Holder, error) {
		return portcheck.Holder{Kind: portcheck.HolderProcess, Name: "httpd"}, nil
	})

	err := plan(context.Background(), s)
	if err == nil {
		t.Fatal("plan: want error for process conflict, got nil")
	}
	wantLine := "fail port 8443 held by httpd"
	if !strings.Contains(buf.String(), wantLine) {
		t.Fatalf("output = %q; want %q", buf.String(), wantLine)
	}
}

func TestPlanTailscaleOtherTargetConflict(t *testing.T) {
	var buf bytes.Buffer
	s := &State{Out: stepline.New(&buf), Instance: instance.Default()}
	plan := defaultPlanTailscale(
		func() (tailscale.Command, bool) { return fakeCmd{}, true },
		func(_ context.Context, _ tailscale.Command, _ instance.Names) (tailscale.State, error) {
			return tailscale.State{OtherTarget: true}, nil
		},
	)

	err := plan(context.Background(), s)
	if err == nil {
		t.Fatal("plan: want error for OtherTarget, got nil")
	}
	wantLine := "fail tailscale TCP 8443 serves another target"
	if !strings.Contains(buf.String(), wantLine) {
		t.Fatalf("output = %q; want %q", buf.String(), wantLine)
	}
}

func TestPlanTailscaleFunnelActiveConflict(t *testing.T) {
	var buf bytes.Buffer
	s := &State{Out: stepline.New(&buf), Instance: instance.Default()}
	plan := defaultPlanTailscale(
		func() (tailscale.Command, bool) { return fakeCmd{}, true },
		func(_ context.Context, _ tailscale.Command, _ instance.Names) (tailscale.State, error) {
			return tailscale.State{FunnelActive: true}, nil
		},
	)

	err := plan(context.Background(), s)
	if err == nil {
		t.Fatal("plan: want error for FunnelActive, got nil")
	}
	wantLine := "fail tailscale funnel is on for port 8443"
	if !strings.Contains(buf.String(), wantLine) {
		t.Fatalf("output = %q; want %q", buf.String(), wantLine)
	}
}

func TestPlanKeepsStoredTailscaleIPAndCertGetsDetected(t *testing.T) {
	dir := t.TempDir()
	deps := baseDeps(dir)
	deps.LoadAnswers = func(hoststate.Paths) (hoststate.Answers, error) {
		return hoststate.Answers{Autostart: "no", TailscaleIP: "100.64.0.1"}, nil
	}
	var saved []hoststate.Answers
	deps.SaveAnswers = func(_ hoststate.Paths, a hoststate.Answers) error {
		saved = append(saved, a)
		return nil
	}
	deps.PlanTailscale = func(_ context.Context, s *State) error {
		s.TailscaleState.Address = "100.64.0.2"
		return nil
	}
	var certIP string
	deps.CertEnsure = func(_ context.Context, _ podman.Command, cfg endpointcert.Config, _ time.Time, _ stepline.Writer) (bool, error) {
		certIP = cfg.TailscaleIP
		return false, nil
	}
	if err := Run(context.Background(), Flags{Autostart: "no"}, deps); err != nil {
		t.Fatalf("Run: %v", err)
	}
	for _, a := range saved {
		if a.TailscaleIP != "100.64.0.1" {
			t.Fatalf("plan saved tailscale_ip %q; only the certificate sequence may change it", a.TailscaleIP)
		}
	}
	if certIP != "100.64.0.2" {
		t.Fatalf("certificate step got TailscaleIP %q; want the detected address", certIP)
	}
}

func TestStepPlanSetsInstanceFromYAML(t *testing.T) {
	dir := t.TempDir()
	cfgDir := filepath.Join(dir, "sag")
	if err := os.MkdirAll(cfgDir, 0o700); err != nil {
		t.Fatal(err)
	}
	yamlContent := "version: 1\nserver:\n  tls_cert: secret:sag-e2e-tls-cert\n  tls_key: secret:sag-e2e-tls-key\ninstance:\n  name: sag-e2e\n  port: 19443\n  image: localhost/sag:devx-e2e\n"
	if err := os.WriteFile(filepath.Join(cfgDir, "sag.yaml"), []byte(yamlContent), 0o600); err != nil {
		t.Fatal(err)
	}

	deps := baseDeps(dir)
	s := &State{
		Flags:    Flags{Autostart: "yes"},
		Asker:    deps.Asker,
		Out:      deps.Out,
		Instance: instance.Default(),
	}

	if err := deps.stepPlan(context.Background(), s); err != nil {
		t.Fatalf("stepPlan: %v", err)
	}
	if s.Instance.Name != "sag-e2e" {
		t.Errorf("s.Instance.Name = %q; want sag-e2e", s.Instance.Name)
	}
	if s.Instance.Port != 19443 {
		t.Errorf("s.Instance.Port = %d; want 19443", s.Instance.Port)
	}
	if s.Instance.Image != "localhost/sag:devx-e2e" {
		t.Errorf("s.Instance.Image = %q; want localhost/sag:devx-e2e", s.Instance.Image)
	}
}

func TestStepPlanDefaultInstanceWhenNoYAML(t *testing.T) {
	dir := t.TempDir()
	deps := baseDeps(dir)
	s := &State{
		Flags:    Flags{Autostart: "yes"},
		Asker:    deps.Asker,
		Out:      deps.Out,
		Instance: instance.Default(),
	}

	if err := deps.stepPlan(context.Background(), s); err != nil {
		t.Fatalf("stepPlan: %v", err)
	}
	want := instance.Default()
	if s.Instance != want {
		t.Errorf("s.Instance = %+v; want %+v", s.Instance, want)
	}
}

func TestStepCertUsesStateInstance(t *testing.T) {
	dir := t.TempDir()
	deps := baseDeps(dir)
	var got instance.Names
	deps.CertEnsure = func(_ context.Context, _ podman.Command, cfg endpointcert.Config, _ time.Time, _ stepline.Writer) (bool, error) {
		got = cfg.Instance
		return false, nil
	}
	want := instance.Names{Name: "sag-e2e", Port: 18443}
	s := &State{Instance: want, Out: stepline.New(io.Discard)}
	if err := deps.stepCert(context.Background(), s); err != nil {
		t.Fatalf("stepCert: %v", err)
	}
	if got != want {
		t.Errorf("cert instance = %+v; want %+v", got, want)
	}
}

func TestAgentOptionsUseStateInstance(t *testing.T) {
	deps := baseDeps(t.TempDir())
	want := instance.Names{Name: "sag-e2e", Port: 18443}
	s := &State{Instance: want, Out: stepline.New(io.Discard)}
	opts := deps.buildAgentOptions(harnessDet{harness: agentsetup.HarnessClaudeCode}, s, map[string]string{})
	if opts.Names != want {
		t.Errorf("agent options names = %+v; want %+v", opts.Names, want)
	}
	if opts.URL != "https://localhost:18443/mcp" {
		t.Errorf("agent options URL = %q; want https://localhost:18443/mcp", opts.URL)
	}
}
