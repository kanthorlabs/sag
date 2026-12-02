package cli

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"testing"

	"github.com/kanthorlabs/sag/internal/podman"
	"github.com/kanthorlabs/sag/internal/service"
)

func withFakePodmanStream(t *testing.T, capture *[][]string) {
	t.Helper()
	old := runPodmanStream
	runPodmanStream = func(_ context.Context, _, _ io.Writer, _ string, args []string) error {
		cp := make([]string, len(args))
		copy(cp, args)
		*capture = append(*capture, cp)
		return nil
	}
	t.Cleanup(func() { runPodmanStream = old })
}

func withFakeUTCToday(t *testing.T, date string) {
	t.Helper()
	old := utcToday
	utcToday = func() string { return date }
	t.Cleanup(func() { utcToday = old })
}

func logsFakeCfg() service.Config {
	return service.Config{Podman: podman.Runner{Path: "/dev/null"}}
}

func callLogsDaemon(t *testing.T, args []string, std IO) int {
	t.Helper()
	fs := logsDaemonNewFlags()
	positionals, err := parseInterspersed(fs, args)
	if err != nil {
		return ExitUsage
	}
	return logsDaemonRun(fs, positionals, std)
}

func callLogsAudit(t *testing.T, args []string, std IO) int {
	t.Helper()
	fs := logsAuditNewFlags()
	positionals, err := parseInterspersed(fs, args)
	if err != nil {
		return ExitUsage
	}
	return logsAuditRun(fs, positionals, std)
}

func TestDaemonFlagsPassed(t *testing.T) {
	cases := []struct {
		name     string
		args     []string
		wantArgs []string
	}{
		{
			name:     "no flags",
			args:     nil,
			wantArgs: []string{"logs", "sag"},
		},
		{
			name:     "follow only",
			args:     []string{"--follow"},
			wantArgs: []string{"logs", "--follow", "sag"},
		},
		{
			name:     "since only",
			args:     []string{"--since", "1h"},
			wantArgs: []string{"logs", "--since", "1h", "sag"},
		},
		{
			name:     "tail only",
			args:     []string{"--tail", "50"},
			wantArgs: []string{"logs", "--tail", "50", "sag"},
		},
		{
			name:     "all flags",
			args:     []string{"--follow", "--since", "30m", "--tail", "100"},
			wantArgs: []string{"logs", "--follow", "--since", "30m", "--tail", "100", "sag"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var captured [][]string
			withFakeNoLockCfg(t, logsFakeCfg())
			withFakePodmanStream(t, &captured)

			std := IO{Out: &bytes.Buffer{}, Err: &bytes.Buffer{}}
			code := callLogsDaemon(t, tc.args, std)
			if code != ExitOK {
				t.Fatalf("exit %d; want %d; stderr: %s", code, ExitOK, std.Err.(*bytes.Buffer).String())
			}
			if len(captured) != 1 {
				t.Fatalf("stream called %d times; want 1", len(captured))
			}
			got := captured[0]
			if len(got) != len(tc.wantArgs) {
				t.Fatalf("args %v; want %v", got, tc.wantArgs)
			}
			for i, w := range tc.wantArgs {
				if got[i] != w {
					t.Fatalf("arg[%d] = %q; want %q (full: %v)", i, got[i], w, got)
				}
			}
		})
	}
}

func TestAuditArgs(t *testing.T) {
	cases := []struct {
		name     string
		today    string
		args     []string
		wantArgs []string
	}{
		{
			name:     "default date",
			today:    "2025-07-04",
			args:     nil,
			wantArgs: []string{"exec", "sag", "sag", "audit", "read", "--date", "2025-07-04"},
		},
		{
			name:     "explicit date",
			today:    "2025-07-04",
			args:     []string{"--date", "2025-01-02"},
			wantArgs: []string{"exec", "sag", "sag", "audit", "read", "--date", "2025-01-02"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			withFakeUTCToday(t, tc.today)

			var captured [][]string
			withFakeNoLockCfg(t, logsFakeCfg())
			withFakePodmanStream(t, &captured)

			std := IO{Out: &bytes.Buffer{}, Err: &bytes.Buffer{}}
			code := callLogsAudit(t, tc.args, std)
			if code != ExitOK {
				t.Fatalf("exit %d; want %d; stderr: %s", code, ExitOK, std.Err.(*bytes.Buffer).String())
			}
			if len(captured) != 1 {
				t.Fatalf("stream called %d times; want 1", len(captured))
			}
			got := captured[0]
			if len(got) != len(tc.wantArgs) {
				t.Fatalf("args %v; want %v", got, tc.wantArgs)
			}
			for i, w := range tc.wantArgs {
				if got[i] != w {
					t.Fatalf("arg[%d] = %q; want %q (full: %v)", i, got[i], w, got)
				}
			}
		})
	}
}

func TestAuditInvalidDate(t *testing.T) {
	var captured [][]string
	withFakeNoLockCfg(t, logsFakeCfg())
	withFakePodmanStream(t, &captured)

	std := IO{Out: &bytes.Buffer{}, Err: &bytes.Buffer{}}
	code := callLogsAudit(t, []string{"--date", "baddate"}, std)
	if code != ExitUsage {
		t.Fatalf("exit %d; want %d (ExitUsage)", code, ExitUsage)
	}
	if len(captured) != 0 {
		t.Fatalf("stream called %d times; want 0 for invalid date", len(captured))
	}
}

func TestAuditRangeExecsPerDay(t *testing.T) {
	withFakeUTCToday(t, "2025-07-10")
	var captured [][]string
	withFakeNoLockCfg(t, logsFakeCfg())
	withFakePodmanStream(t, &captured)

	std := IO{Out: &bytes.Buffer{}, Err: &bytes.Buffer{}}
	code := callLogsAudit(t, []string{"--from", "2025-07-08", "--to", "2025-07-10"}, std)
	if code != ExitOK {
		t.Fatalf("exit %d; want %d; stderr: %s", code, ExitOK, std.Err.(*bytes.Buffer).String())
	}
	wantDates := []string{"2025-07-08", "2025-07-09", "2025-07-10"}
	if len(captured) != len(wantDates) {
		t.Fatalf("stream called %d times; want %d", len(captured), len(wantDates))
	}
	for i, date := range wantDates {
		args := captured[i]
		if args[len(args)-1] != date {
			t.Fatalf("call[%d]: last arg = %q; want %q (full: %v)", i, args[len(args)-1], date, args)
		}
	}
}

func TestAuditRangeDefaultTo(t *testing.T) {
	withFakeUTCToday(t, "2025-07-05")
	var captured [][]string
	withFakeNoLockCfg(t, logsFakeCfg())
	withFakePodmanStream(t, &captured)

	std := IO{Out: &bytes.Buffer{}, Err: &bytes.Buffer{}}
	code := callLogsAudit(t, []string{"--from", "2025-07-04"}, std)
	if code != ExitOK {
		t.Fatalf("exit %d; want %d; stderr: %s", code, ExitOK, std.Err.(*bytes.Buffer).String())
	}
	wantDates := []string{"2025-07-04", "2025-07-05"}
	if len(captured) != len(wantDates) {
		t.Fatalf("stream called %d times; want %d", len(captured), len(wantDates))
	}
	for i, date := range wantDates {
		args := captured[i]
		if args[len(args)-1] != date {
			t.Fatalf("call[%d]: last arg = %q; want %q (full: %v)", i, args[len(args)-1], date, args)
		}
	}
}

func withFakePodmanStreamErr(t *testing.T, capture *[][]string, failOn string) {
	t.Helper()
	old := runPodmanStream
	runPodmanStream = func(_ context.Context, _, _ io.Writer, _ string, args []string) error {
		cp := make([]string, len(args))
		copy(cp, args)
		*capture = append(*capture, cp)
		if len(args) > 0 && args[len(args)-1] == failOn {
			return fmt.Errorf("exec failed for %s", failOn)
		}
		return nil
	}
	t.Cleanup(func() { runPodmanStream = old })
}

func TestAuditRangeFailingDayStops(t *testing.T) {
	withFakeUTCToday(t, "2025-07-10")
	var captured [][]string
	withFakeNoLockCfg(t, logsFakeCfg())
	withFakePodmanStreamErr(t, &captured, "2025-07-09")

	std := IO{Out: &bytes.Buffer{}, Err: &bytes.Buffer{}}
	code := callLogsAudit(t, []string{"--from", "2025-07-08", "--to", "2025-07-10"}, std)
	if code != ExitFailure {
		t.Fatalf("exit %d; want %d (ExitFailure)", code, ExitFailure)
	}
	if len(captured) != 2 {
		t.Fatalf("stream called %d times; want 2 (stopped after failure)", len(captured))
	}
}

func TestAuditRangeMissingDayContinues(t *testing.T) {
	withFakeUTCToday(t, "2025-07-10")
	callCount := 0
	old := runPodmanStream
	runPodmanStream = func(_ context.Context, _, _ io.Writer, _ string, args []string) error {
		callCount++
		return nil
	}
	t.Cleanup(func() { runPodmanStream = old })

	withFakeNoLockCfg(t, logsFakeCfg())

	std := IO{Out: &bytes.Buffer{}, Err: &bytes.Buffer{}}
	code := callLogsAudit(t, []string{"--from", "2025-07-08", "--to", "2025-07-10"}, std)
	if code != ExitOK {
		t.Fatalf("exit %d; want %d; stderr: %s", code, ExitOK, std.Err.(*bytes.Buffer).String())
	}
	if callCount != 3 {
		t.Fatalf("stream called %d times; want 3 (one per day)", callCount)
	}
}
