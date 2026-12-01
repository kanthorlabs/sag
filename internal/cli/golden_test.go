package cli

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	_ "github.com/kanthorlabs/sag/internal/adapter/postgres"
	"github.com/kanthorlabs/sag/internal/daemon"
)

var update = flag.Bool("update", false, "update golden files in testdata/")

type goldenCase struct {
	name  string
	args  []string
	mode  Mode
	setup func(t *testing.T)
}

func captureRun(args []string, mode Mode) (exit int, out, errOut string) {
	outBuf, errBuf := &bytes.Buffer{}, &bytes.Buffer{}
	std := IO{
		In:         strings.NewReader(""),
		Out:        outBuf,
		Err:        errBuf,
		IsTerminal: func(any) bool { return false },
		Mode:       mode,
	}
	exit = Run(args, std)
	return exit, outBuf.String(), errBuf.String()
}

func goldenPath(name string) string {
	return filepath.Join("testdata", name+".txt")
}

func writeGoldenFile(t *testing.T, name string, exit int, out, errOut string) {
	t.Helper()
	content := fmt.Sprintf("exit:%d\n--- stdout ---\n%s--- stderr ---\n%s", exit, out, errOut)
	if err := os.WriteFile(goldenPath(name), []byte(content), 0o644); err != nil {
		t.Fatalf("write golden %s: %v", name, err)
	}
}

func readGoldenFile(t *testing.T, name string) (exit int, out, errOut string) {
	t.Helper()
	raw, err := os.ReadFile(goldenPath(name))
	if err != nil {
		t.Fatalf("read golden %s: %v (run with -update to create)", name, err)
	}
	content := string(raw)
	const stdoutSep = "--- stdout ---\n"
	const stderrSep = "--- stderr ---\n"
	exitLine, rest, _ := strings.Cut(content, "\n")
	exitStr := strings.TrimPrefix(exitLine, "exit:")
	n, parseErr := strconv.Atoi(exitStr)
	if parseErr != nil {
		t.Fatalf("golden %s: bad exit line %q", name, exitLine)
	}
	_, rest, _ = strings.Cut(rest, stdoutSep)
	outPart, stderrPart, _ := strings.Cut(rest, stderrSep)
	return n, outPart, stderrPart
}

func mockRunDaemon(t *testing.T) {
	t.Helper()
	saved := runDaemon
	t.Cleanup(func() { runDaemon = saved })
	runDaemon = func(_ context.Context, _ daemon.Options) error { return nil }
}

func mockPathsForGolden(t *testing.T) {
	t.Helper()
	saved := paths
	t.Cleanup(func() { paths = saved })
	paths = Paths{
		Config:    filepath.Join("..", "config", "testdata", "valid.yaml"),
		Secrets:   filepath.Join(t.TempDir(), "absent"),
		SecretUID: os.Getuid(),
		State:     "/var/lib/sag",
	}
}

func mockUIDForGolden(t *testing.T, id int) {
	t.Helper()
	saved := uid
	t.Cleanup(func() { uid = saved })
	uid = func() int { return id }
}

func TestGolden(t *testing.T) {
	cases := []goldenCase{
		// routing: empty and unknown commands
		{name: "route_nil", args: nil, mode: ModeContainer},
		{name: "route_empty", args: []string{}, mode: ModeContainer},
		{name: "route_unknown_top", args: []string{"nope"}, mode: ModeContainer},
		{name: "route_partial_jwt", args: []string{"jwt"}, mode: ModeContainer},
		{name: "route_partial_ext_delete", args: []string{"extension", "delete"}, mode: ModeContainer},
		{name: "route_flaglike_first", args: []string{"--help"}, mode: ModeContainer},
		{name: "route_flaglike_then_known", args: []string{"--help", "version"}, mode: ModeContainer},
		{name: "route_partial_config", args: []string{"config"}, mode: ModeContainer},
		{name: "route_partial_service", args: []string{"service"}, mode: ModeContainer},
		{name: "route_partial_logs", args: []string{"logs"}, mode: ModeContainer},
		{name: "route_partial_agent", args: []string{"agent"}, mode: ModeContainer},
		{name: "route_partial_credential", args: []string{"credential"}, mode: ModeContainer},
		{name: "route_partial_resource", args: []string{"resource"}, mode: ModeContainer},

		// host guard: internal commands refuse on host
		{name: "guard_serve_on_host", args: []string{"serve"}, mode: ModeHost},
		{name: "guard_credential_check_on_host", args: []string{"credential", "check"}, mode: ModeHost},
		{name: "guard_audit_read_on_host", args: []string{"audit", "read"}, mode: ModeHost},
		{name: "guard_agent_issue_on_host", args: []string{"agent", "issue", "sub"}, mode: ModeHost},
		{name: "guard_dep_reload_on_host", args: []string{"dep", "reload"}, mode: ModeHost},
		{name: "guard_dep_status_on_host", args: []string{"dep", "status"}, mode: ModeHost},

		// host guard: root refused for host-only commands
		{
			name: "guard_root_bootstrap", args: []string{"bootstrap"}, mode: ModeHost,
			setup: func(t *testing.T) { mockUIDForGolden(t, 0) },
		},
		{
			name: "guard_root_service_start", args: []string{"service", "start"}, mode: ModeHost,
			setup: func(t *testing.T) { mockUIDForGolden(t, 0) },
		},
		{
			name: "guard_root_service_stop", args: []string{"service", "stop"}, mode: ModeHost,
			setup: func(t *testing.T) { mockUIDForGolden(t, 0) },
		},
		{
			name: "guard_root_credential_create", args: []string{"credential", "create"}, mode: ModeHost,
			setup: func(t *testing.T) { mockUIDForGolden(t, 0) },
		},
		{
			name: "guard_root_credential_refresh", args: []string{"credential", "refresh"}, mode: ModeHost,
			setup: func(t *testing.T) { mockUIDForGolden(t, 0) },
		},
		{
			name: "guard_root_jwt_generate", args: []string{"jwt", "generate", "sub"}, mode: ModeHost,
			setup: func(t *testing.T) { mockUIDForGolden(t, 0) },
		},

		// version
		{name: "version_container", args: []string{"version"}, mode: ModeContainer},
		{name: "version_host", args: []string{"version"}, mode: ModeHost},
		{name: "version_extra_arg", args: []string{"version", "extra"}, mode: ModeContainer},
		{name: "version_multiple_extra", args: []string{"version", "a", "b"}, mode: ModeContainer},
		// current behavior before PR1: --help is an extra arg → usage
		{name: "version_help_flag", args: []string{"version", "--help"}, mode: ModeContainer},

		// serve (kindInternal: runs in container mode; refused on host)
		{
			name: "serve_ok", args: []string{"serve"}, mode: ModeContainer,
			setup: func(t *testing.T) { mockRunDaemon(t) },
		},
		{name: "serve_extra_arg", args: []string{"serve", "extra"}, mode: ModeContainer},
		{name: "serve_multiple_extra", args: []string{"serve", "a", "b"}, mode: ModeContainer},
		// current behavior before PR1: --help is extra arg → usage
		{name: "serve_help_flag", args: []string{"serve", "--help"}, mode: ModeContainer},

		// config check (kindAny: runs in both modes)
		{
			name: "config_check_ok", args: []string{"config", "check"}, mode: ModeContainer,
			setup: func(t *testing.T) { mockPathsForGolden(t) },
		},
		{
			name: "config_check_explicit", mode: ModeContainer,
			args:  []string{"config", "check", "--config", filepath.Join("..", "config", "testdata", "valid.yaml")},
			setup: func(t *testing.T) { mockPathsForGolden(t) },
		},
		{
			name: "config_check_ok_host", args: []string{"config", "check"}, mode: ModeHost,
			setup: func(t *testing.T) { mockPathsForGolden(t) },
		},
		{name: "config_check_extra_arg", args: []string{"config", "check", "extra"}, mode: ModeContainer},
		{name: "config_check_missing_config_value", args: []string{"config", "check", "--config"}, mode: ModeContainer},
		{name: "config_check_unknown_flag", args: []string{"config", "check", "--nope"}, mode: ModeContainer},
		// current behavior before PR1: --help triggers flag parse error → usage
		{name: "config_check_help_flag", args: []string{"config", "check", "--help"}, mode: ModeContainer},
		{name: "config_check_flag_then_extra", args: []string{"config", "check", "--config", "x.yaml", "extra"}, mode: ModeContainer},
		// current behavior: ["config", "--help", "check"] does not match ["config","check"] → usage
		{name: "config_flag_between_subcommands", args: []string{"config", "--help", "check"}, mode: ModeContainer},

		// jwt generate (kindHostOnly: guard passes in container mode; host mode dispatches to host form)
		// container mode: terminal check fails before config load → safe
		{name: "jwt_generate_no_args_container", args: []string{"jwt", "generate"}, mode: ModeContainer},
		// host mode: --json check is before any external call → safe
		{name: "jwt_generate_json_host", args: []string{"jwt", "generate", "--json"}, mode: ModeHost},
		{name: "jwt_generate_json_before_sub_host", args: []string{"jwt", "generate", "--json", "sub"}, mode: ModeHost},
		{name: "jwt_generate_sub_json_host", args: []string{"jwt", "generate", "sub", "--json"}, mode: ModeHost},
		{name: "jwt_generate_sub_json_extra_host", args: []string{"jwt", "generate", "sub", "extra", "--json"}, mode: ModeHost},
		// host mode no args: same --json check → no --json found, then terminal check → ExitRefusal
		{name: "jwt_generate_no_args_host", args: []string{"jwt", "generate"}, mode: ModeHost},

		// credential refresh (kindHostOnly)
		// no args: flag parse ok, NArg==0 and !expired → usage (before config load)
		{name: "credential_refresh_no_args_host", args: []string{"credential", "refresh"}, mode: ModeHost},
		// LC-AC14: --quiet never exits 2
		{name: "credential_refresh_quiet_only", args: []string{"credential", "refresh", "--quiet"}, mode: ModeHost},
		{name: "credential_refresh_quiet_unknown", args: []string{"credential", "refresh", "--quiet", "--unknown-flag"}, mode: ModeHost},
		// without --quiet: unknown flag → usage
		{name: "credential_refresh_unknown_flag", args: []string{"credential", "refresh", "--unknown-flag"}, mode: ModeHost},

		// credential delete (kindHostOnly)
		// ParseDeleteArgs checks flags before openTTY → safe for these cases
		{name: "credential_delete_no_args_host", args: []string{"credential", "delete"}, mode: ModeHost},
		{name: "credential_delete_yes_flag", args: []string{"credential", "delete", "--yes"}, mode: ModeHost},
		{name: "credential_delete_yes_name", args: []string{"credential", "delete", "--yes", "res"}, mode: ModeHost},
		{name: "credential_delete_extra_arg", args: []string{"credential", "delete", "res", "extra"}, mode: ModeHost},

		// credential login (kindHostOnly) — CL-AC5: exact usage text
		// len==0 check is before config load → safe
		{name: "credential_login_no_args_host", args: []string{"credential", "login"}, mode: ModeHost},
		// separator check is before config load → safe
		{name: "credential_login_no_separator", args: []string{"credential", "login", "aws/x"}, mode: ModeHost},
		{name: "credential_login_no_separator_argv", args: []string{"credential", "login", "aws/x", "argv1"}, mode: ModeHost},
		// empty argv after -- check is before config load → safe
		{name: "credential_login_empty_argv_after_sep", args: []string{"credential", "login", "aws/x", "--"}, mode: ModeHost},

		// credential create (kindHostOnly, but guard passes in container mode too)
		// parseCredentialCreateFlags checks len==0 before config load → safe
		{name: "credential_create_no_args", args: []string{"credential", "create"}, mode: ModeContainer},
		// kind required check is before config load → safe
		{name: "credential_create_no_kind", args: []string{"credential", "create", "myres"}, mode: ModeContainer},
		// --kind=aws-ssm (eq form) does not trigger dep routing → parseCredentialCreateFlags → extra positional → usage
		{name: "credential_create_kind_eq_awsssm_extra", args: []string{"credential", "create", "--kind=aws-ssm", "x"}, mode: ModeContainer},
		// --kind aws-ssm (space form) triggers dep routing → target required check is before config load → safe
		{name: "credential_create_awsssm_no_target", args: []string{"credential", "create", "myres", "--kind", "aws-ssm"}, mode: ModeContainer},

		// extension approve (kindHostOnly)
		// --json check and terminal check are before external calls → safe
		{name: "extension_approve_json_flag", args: []string{"extension", "approve", "--json"}, mode: ModeHost},
		{name: "extension_approve_json_before_res", args: []string{"extension", "approve", "--json", "res"}, mode: ModeHost},
		{name: "extension_approve_no_terminal", args: []string{"extension", "approve", "res"}, mode: ModeHost},
		{name: "extension_approve_no_args", args: []string{"extension", "approve"}, mode: ModeHost},

		// dep reload (kindInternal: runs in container mode)
		// len<1 check is before socket dial → safe
		{name: "dep_reload_no_args_container", args: []string{"dep", "reload"}, mode: ModeContainer},

		// resource test (kindHostOnly, container mode guard passes)
		// len!=1 check is before config/podman calls → safe
		{name: "resource_test_no_args_container", args: []string{"resource", "test"}, mode: ModeContainer},

		// agent issue (kindInternal: runs in container mode; refused on host)
		// len!=1 check is before config/key load → safe
		{name: "agent_issue_no_args_container", args: []string{"agent", "issue"}, mode: ModeContainer},
		// len==1 → safe terminal check, then tries config load → real side effect → DROPPED
		// (see dropped cases list at end of file)

		// credential inspect (kindHostOnly, container mode guard passes)
		// len==0 check is before config load → safe
		{name: "credential_inspect_no_args_container", args: []string{"credential", "inspect"}, mode: ModeContainer},

		// credential list: flag parse errors are before config load → safe
		{name: "credential_list_unknown_flag_container", args: []string{"credential", "list", "--nope"}, mode: ModeContainer},
		{name: "credential_list_extra_arg_container", args: []string{"credential", "list", "extra"}, mode: ModeContainer},
	}

	// Dropped cases (would reach real Podman, config lock, or network calls):
	//   agent_issue_one_arg       — agentIssue("sub") calls loadAgentIssuer → config.Load
	//   credential_refresh_expired — --expired flag causes config load before error
	//   credential_delete_name    — credentialDelete("res") calls openTTY → /dev/tty
	//   credential_list_ok        — credentialList() calls buildCfgNoLockFn → config/podman
	//   credential_inspect_name   — credentialInspect("res") calls buildCfgNoLockFn → config
	//   dep_status                — depStatus() dials reload socket immediately
	//   dep_reload_dep            — depReload("dep") dials reload socket
	//   service_start/stop        — reach systemctl
	//   logs_daemon/audit         — reach log files or systemd
	//   agent_setup               — reaches network/podman
	//   bootstrap                 — reaches podman
	//   extension_revoke          — loadHostPodmanPath → host state
	//   resource_test_name        — runPreflight → config load

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if tc.setup != nil {
				tc.setup(t)
			}
			exit, out, errOut := captureRun(tc.args, tc.mode)
			if *update {
				writeGoldenFile(t, tc.name, exit, out, errOut)
				return
			}
			wantExit, wantOut, wantErr := readGoldenFile(t, tc.name)
			if exit != wantExit {
				t.Errorf("exit = %d; want %d", exit, wantExit)
			}
			if out != wantOut {
				t.Errorf("stdout =\n%q\nwant:\n%q", out, wantOut)
			}
			if errOut != wantErr {
				t.Errorf("stderr =\n%q\nwant:\n%q", errOut, wantErr)
			}
		})
	}
}
