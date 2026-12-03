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
	savedResolve := resolveHostConfigPathFn
	t.Cleanup(func() { resolveHostConfigPathFn = savedResolve })
	resolveHostConfigPathFn = func() (string, error) {
		return filepath.Join("..", "config", "testdata", "valid.yaml"), nil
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
		{name: "guard_resource_check_on_host", args: []string{"resource", "check"}, mode: ModeHost},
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
			name: "guard_root_resource_create", args: []string{"resource", "create"}, mode: ModeHost,
			setup: func(t *testing.T) { mockUIDForGolden(t, 0) },
		},
		{
			name: "guard_root_dependency_refresh", args: []string{"dependency", "refresh"}, mode: ModeHost,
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

		// dependency refresh (kindHostOnly)
		// no args: flag parse ok, NArg==0 and !expired → usage (before config load)
		{name: "dependency_refresh_no_args_host", args: []string{"dependency", "refresh"}, mode: ModeHost},
		// LC-AC14: --quiet never exits 2
		{name: "dependency_refresh_quiet_only", args: []string{"dependency", "refresh", "--quiet"}, mode: ModeHost},
		{name: "dependency_refresh_quiet_unknown", args: []string{"dependency", "refresh", "--quiet", "--unknown-flag"}, mode: ModeHost},
		// without --quiet: unknown flag → usage
		{name: "dependency_refresh_unknown_flag", args: []string{"dependency", "refresh", "--unknown-flag"}, mode: ModeHost},

		// resource delete (kindHostOnly)
		// ParseDeleteArgs checks flags before openTTY → safe for these cases
		{name: "resource_delete_no_args_host", args: []string{"resource", "delete"}, mode: ModeHost},
		{name: "resource_delete_yes_flag", args: []string{"resource", "delete", "--yes"}, mode: ModeHost},
		{name: "resource_delete_yes_name", args: []string{"resource", "delete", "--yes", "res"}, mode: ModeHost},
		{name: "resource_delete_extra_arg", args: []string{"resource", "delete", "res", "extra"}, mode: ModeHost},

		// dependency login (kindHostOnly)
		// len==0 check is before config load → safe
		{name: "dependency_login_no_args_host", args: []string{"dependency", "login"}, mode: ModeHost},
		// separator check is before config load → safe
		{name: "dependency_login_no_separator", args: []string{"dependency", "login", "aws/x"}, mode: ModeHost},
		{name: "dependency_login_no_separator_argv", args: []string{"dependency", "login", "aws/x", "argv1"}, mode: ModeHost},
		{name: "dependency_login_help_flag", args: []string{"dependency", "login", "--help"}, mode: ModeHost},
		{name: "dependency_login_has_separator_flag", args: []string{"dependency", "login", "aws/x", "--has-separator", "argv1"}, mode: ModeHost},
		{name: "dependency_login_extra_before_separator", args: []string{"dependency", "login", "aws/x", "extra", "--", "argv1"}, mode: ModeHost},
		// empty argv after -- check is before config load → safe
		{name: "dependency_login_empty_argv_after_sep", args: []string{"dependency", "login", "aws/x", "--"}, mode: ModeHost},

		// resource create (kindHostOnly, but guard passes in container mode too)
		// len==0 check before config load → safe
		{name: "resource_create_no_args", args: []string{"resource", "create"}, mode: ModeContainer},
		// kind required check is before config load → safe
		{name: "resource_create_no_kind", args: []string{"resource", "create", "myres"}, mode: ModeContainer},
		// --kind aws-ssm → resource create refuses with "dependency kind" message → ExitUsage (before config load)
		{name: "resource_create_kind_awsssm", args: []string{"resource", "create", "x", "--kind", "aws-ssm"}, mode: ModeContainer},
		// dependency create without --target → target required check is before config load → safe
		{name: "dependency_create_no_target", args: []string{"dependency", "create", "myres", "--kind", "aws-ssm"}, mode: ModeContainer},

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

		// resource inspect (kindHostOnly, container mode guard passes)
		// len==0 check is before config load → safe
		{name: "resource_inspect_no_args_container", args: []string{"resource", "inspect"}, mode: ModeContainer},

		// resource list: flag parse errors are before config load → safe
		{name: "resource_list_unknown_flag_container", args: []string{"resource", "list", "--nope"}, mode: ModeContainer},
		{name: "resource_list_extra_arg_container", args: []string{"resource", "list", "extra"}, mode: ModeContainer},

		// --help: tree commands print synopsis+flags to stdout and exit 0
		{name: "logs_daemon_help_flag", args: []string{"logs", "daemon", "--help"}, mode: ModeHost},
		{name: "logs_daemon_h_flag", args: []string{"logs", "daemon", "-h"}, mode: ModeHost},
		{name: "logs_audit_help_flag", args: []string{"logs", "audit", "--help"}, mode: ModeHost},
		{name: "service_start_help_flag", args: []string{"service", "start", "--help"}, mode: ModeHost},
		{name: "service_stop_help_flag", args: []string{"service", "stop", "--help"}, mode: ModeHost},

		// agent setup: "--help" treated as unknown harness name → ExitUsage
		{name: "agent_setup_help_flag", args: []string{"agent", "setup", "--help"}, mode: ModeHost},
		// agent setup claude-code: harness valid, then fs.Parse(["--help"]) → flag writes to stderr → ExitUsage
		{name: "agent_setup_claudecode_help_flag", args: []string{"agent", "setup", "claude-code", "--help"}, mode: ModeHost},

		// bootstrap: fs.SetOutput(std.Err) then fs.Parse → flag writes usage to stderr → ExitUsage
		{name: "bootstrap_help_flag", args: []string{"bootstrap", "--help"}, mode: ModeHost},

		// resource check (kindInternal, runs in container): fs.SetOutput(std.Err) → ExitUsage
		{name: "resource_check_help_flag", args: []string{"resource", "check", "--help"}, mode: ModeContainer},

		// audit read: fs.SetOutput(std.Err) then fs.Parse → flag writes to stderr → ExitUsage
		{name: "audit_read_help_flag", args: []string{"audit", "read", "--help"}, mode: ModeContainer, setup: func(t *testing.T) { withFakeUTCToday(t, "2026-01-02") }},

		// dependency refresh: flag writes to stderr → ExitUsage (--quiet check: not in args → ExitUsage)
		{name: "dependency_refresh_help_flag", args: []string{"dependency", "refresh", "--help"}, mode: ModeHost},

		// resource list: flag writes to stderr → ExitUsage (before buildCfgNoLockFn)
		{name: "resource_list_help_flag", args: []string{"resource", "list", "--help"}, mode: ModeHost},

		// resource inspect x --help: name="x", then fs.Parse(["--help"]) → ExitUsage (before buildCfgNoLockFn)
		{name: "resource_inspect_x_help_flag", args: []string{"resource", "inspect", "x", "--help"}, mode: ModeHost},

		// resource create x --help: flag writes to stderr → ExitUsage (before buildCfgFn)
		{name: "resource_create_x_help_flag", args: []string{"resource", "create", "x", "--help"}, mode: ModeHost},

		// resource delete --help: ParseDeleteArgs returns ErrDeleteFlagRejected → ExitUsage (before openTTY)
		{name: "resource_delete_help_flag", args: []string{"resource", "delete", "--help"}, mode: ModeHost},

		// logs: bad flag and extra arg (all before buildCfgNoLockFn)
		{name: "logs_daemon_bad_flag", args: []string{"logs", "daemon", "--bogus"}, mode: ModeHost},
		{name: "logs_daemon_extra_arg", args: []string{"logs", "daemon", "extra"}, mode: ModeHost},
		{name: "logs_audit_bad_flag", args: []string{"logs", "audit", "--bogus"}, mode: ModeHost},
		{name: "logs_audit_extra_arg", args: []string{"logs", "audit", "extra"}, mode: ModeHost},
		{name: "logs_audit_bad_date", args: []string{"logs", "audit", "--date", "not-a-date"}, mode: ModeHost},
		{name: "logs_audit_date_with_from", args: []string{"logs", "audit", "--date", "2026-01-01", "--from", "2026-01-01"}, mode: ModeHost},
		{name: "logs_audit_date_with_to", args: []string{"logs", "audit", "--date", "2026-01-01", "--to", "2026-01-02"}, mode: ModeHost},
		{name: "logs_audit_to_without_from", args: []string{"logs", "audit", "--to", "2026-01-01"}, mode: ModeHost},
		{name: "logs_audit_from_after_to", args: []string{"logs", "audit", "--from", "2026-01-10", "--to", "2026-01-01"}, mode: ModeHost},
		{name: "logs_audit_range_too_long", args: []string{"logs", "audit", "--from", "2025-01-01", "--to", "2026-01-02"}, mode: ModeHost},
		{name: "logs_audit_invalid_from", args: []string{"logs", "audit", "--from", "2026-13-01"}, mode: ModeHost},
		{name: "logs_audit_invalid_to", args: []string{"logs", "audit", "--from", "2026-01-01", "--to", "2026-02-30"}, mode: ModeHost},

		// logs: flag-after-positional and -- with extra args
		{name: "logs_daemon_extra_then_flag", args: []string{"logs", "daemon", "extra", "--follow"}, mode: ModeHost},
		{name: "logs_daemon_dashdash_extra", args: []string{"logs", "daemon", "--", "extra"}, mode: ModeHost},
		{name: "logs_audit_extra_then_flag", args: []string{"logs", "audit", "extra", "--date", "2026-01-01"}, mode: ModeHost},
		{name: "logs_audit_dashdash_extra", args: []string{"logs", "audit", "--", "extra"}, mode: ModeHost},

		// service start/stop: extra arg, bad flag, and -- with extra args
		{name: "service_start_extra_arg", args: []string{"service", "start", "extra"}, mode: ModeHost},
		{name: "service_start_bad_flag", args: []string{"service", "start", "--bogus"}, mode: ModeHost},
		{name: "service_stop_extra_arg", args: []string{"service", "stop", "extra"}, mode: ModeHost},
		{name: "service_stop_bad_flag", args: []string{"service", "stop", "--bogus"}, mode: ModeHost},
		{name: "service_start_dashdash_extra", args: []string{"service", "start", "--", "extra"}, mode: ModeHost},
		{name: "service_stop_dashdash_extra", args: []string{"service", "stop", "--", "extra"}, mode: ModeHost},

		// agent setup: each failure point before hoststate.ResolvePaths
		{name: "agent_setup_no_harness_host", args: []string{"agent", "setup"}, mode: ModeHost},
		{name: "agent_setup_unknown_harness_host", args: []string{"agent", "setup", "badharness"}, mode: ModeHost},
		{name: "agent_setup_bad_flag_host", args: []string{"agent", "setup", "claude-code", "--bogus"}, mode: ModeHost},
		// token.ValidSub("Bad") fails before hoststate.ResolvePaths
		{name: "agent_setup_invalid_sub_host", args: []string{"agent", "setup", "claude-code", "--sub", "Bad"}, mode: ModeHost},
		// container mode: "runs only on the host" → ExitFailure
		{name: "agent_setup_container", args: []string{"agent", "setup", "claude-code"}, mode: ModeContainer},

		// bootstrap: flag errors before runBootstrap
		{name: "bootstrap_bad_flag", args: []string{"bootstrap", "--bogus"}, mode: ModeHost},
		{name: "bootstrap_extra_arg", args: []string{"bootstrap", "extra"}, mode: ModeHost},
		{name: "bootstrap_bad_autostart", args: []string{"bootstrap", "--autostart", "maybe"}, mode: ModeHost},

		// resource test: len!=1 check before loadResourceNames/runPreflight
		{name: "resource_test_all_with_name", args: []string{"resource", "test", "--all", "extra"}, mode: ModeContainer},
		{name: "resource_test_two_names", args: []string{"resource", "test", "name1", "name2"}, mode: ModeContainer},

		// resource create x --kind postgres --bogus: flag error before buildCfgFn
		{name: "resource_create_name_bad_flag", args: []string{"resource", "create", "x", "--kind", "postgres", "--bogus"}, mode: ModeContainer},
		{name: "resource_inspect_name_bad_flag", args: []string{"resource", "inspect", "x", "--bogus"}, mode: ModeContainer},

		{name: "resource_list_dashdash_extra", args: []string{"resource", "list", "--", "extra"}, mode: ModeContainer},
		{name: "resource_inspect_json_no_name", args: []string{"resource", "inspect", "--json"}, mode: ModeContainer},
		{name: "resource_delete_name_bad_flag", args: []string{"resource", "delete", "res", "--bogus"}, mode: ModeHost},
		{name: "resource_delete_dashdash_twoargs", args: []string{"resource", "delete", "--", "res", "extra"}, mode: ModeHost},
	}

	// Dropped cases (would reach real Podman, config lock, or network calls):

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			blockHostProcesses(t)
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
