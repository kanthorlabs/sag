package deps_test

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/kanthorlabs/sag/internal/deps"
	"github.com/kanthorlabs/sag/internal/pins"
	"github.com/kanthorlabs/sag/internal/stepline"
)

func releaseItem(version string) pins.Item {
	return pins.Item{
		Name: "podman", Version: version, Platform: "darwin/arm64",
		Source: "release", Locator: "https://example.com/p.pkg", SHA256: "abc123",
	}
}

func aptReleaseItem(version string) pins.Item {
	return pins.Item{
		Name: "podman", Version: version, Platform: "linux/*",
		Source: "apt", Locator: "podman", SHA256: "-",
	}
}

func newAcceptOut(w io.Writer) stepline.Writer {
	return stepline.New(w)
}

func TestOlderWithFlagWarnsAndContinues(t *testing.T) {
	var buf strings.Builder
	d := deps.Deps{
		PodmanVersion: func(_ context.Context, _ string) (string, error) {
			return "4.0.0", nil
		},
		IsAbsent:            func() bool { return false },
		AcceptPodmanVersion: true,
		Out:                 newAcceptOut(&buf),
	}

	plan, err := d.Make(context.Background(), []pins.Item{releaseItem("5.0.0")}, "/usr/bin/podman", nil)
	if err != nil {
		t.Fatalf("Make with --accept-podman-version: want nil error, got %v", err)
	}
	if len(plan.Items) != 1 {
		t.Fatalf("plan.Items = %+v; want one item", plan.Items)
	}
	if !strings.Contains(buf.String(), "warn podman") {
		t.Fatalf("output = %q; want 'warn podman' line", buf.String())
	}
	if strings.Contains(buf.String(), "fail") {
		t.Fatalf("output = %q; must not contain 'fail'", buf.String())
	}
}

func TestOlderWithoutFlagFailsAndPrintsHint(t *testing.T) {
	var stepBuf strings.Builder
	var printBuf strings.Builder
	d := deps.Deps{
		PodmanVersion: func(_ context.Context, _ string) (string, error) {
			return "4.0.0", nil
		},
		IsAbsent:            func() bool { return false },
		AcceptPodmanVersion: false,
		Out:                 newAcceptOut(&stepBuf),
		Print:               &printBuf,
	}

	_, err := d.Make(context.Background(), []pins.Item{releaseItem("5.0.0")}, "/usr/bin/podman", nil)
	var olderErr *deps.OlderError
	if !errors.As(err, &olderErr) {
		t.Fatalf("Make err = %v; want OlderError", err)
	}
	if !strings.Contains(stepBuf.String(), "fail podman") {
		t.Fatalf("step output = %q; want 'fail podman' line", stepBuf.String())
	}
	if !strings.Contains(printBuf.String(), "--accept-podman-version") {
		t.Fatalf("hint output = %q; want '--accept-podman-version' in hint", printBuf.String())
	}
}

func TestAptOlderWithFlagWarnsAndContinues(t *testing.T) {
	var buf strings.Builder
	d := deps.Deps{
		AptCandidateVersion: func(_ context.Context, _ string) (string, error) {
			return "5.0.0", nil
		},
		IsAbsent:            func() bool { return false },
		AcceptPodmanVersion: true,
		Out:                 newAcceptOut(&buf),
	}

	plan, err := d.Make(context.Background(), []pins.Item{aptReleaseItem("5.4.2")}, "/usr/bin/podman", nil)
	if err != nil {
		t.Fatalf("Make (apt) with --accept-podman-version: want nil error, got %v", err)
	}
	if len(plan.Items) != 1 {
		t.Fatalf("plan.Items = %+v; want one item", plan.Items)
	}
	if !strings.Contains(buf.String(), "warn podman") {
		t.Fatalf("output = %q; want 'warn podman' line", buf.String())
	}
	if strings.Contains(buf.String(), "fail") {
		t.Fatalf("output = %q; must not contain 'fail'", buf.String())
	}
}

func TestAptOlderWithoutFlagFailsAndPrintsHint(t *testing.T) {
	var stepBuf strings.Builder
	var printBuf strings.Builder
	d := deps.Deps{
		AptCandidateVersion: func(_ context.Context, _ string) (string, error) {
			return "5.0.0", nil
		},
		IsAbsent:            func() bool { return false },
		AcceptPodmanVersion: false,
		Out:                 newAcceptOut(&stepBuf),
		Print:               &printBuf,
	}

	_, err := d.Make(context.Background(), []pins.Item{aptReleaseItem("5.4.2")}, "/usr/bin/podman", nil)
	var olderErr *deps.AptOlderCandidateError
	if !errors.As(err, &olderErr) {
		t.Fatalf("Make (apt) err = %v; want AptOlderCandidateError", err)
	}
	if !strings.Contains(stepBuf.String(), "fail podman") {
		t.Fatalf("step output = %q; want 'fail podman' line", stepBuf.String())
	}
	if !strings.Contains(printBuf.String(), "--accept-podman-version") {
		t.Fatalf("hint output = %q; want '--accept-podman-version' in hint", printBuf.String())
	}
}

func TestAptNoCandidateFailsEvenWithFlag(t *testing.T) {
	d := deps.Deps{
		AptCandidateVersion: func(_ context.Context, _ string) (string, error) {
			return "", nil
		},
		IsAbsent:            func() bool { return true },
		AcceptPodmanVersion: true,
		Out:                 newAcceptOut(io.Discard),
	}

	_, err := d.Make(context.Background(), []pins.Item{aptReleaseItem("5.4.2")}, "", nil)
	var noCandidate *deps.AptNoCandidateError
	if !errors.As(err, &noCandidate) {
		t.Fatalf("Make (apt no candidate) with flag: want AptNoCandidateError, got %v", err)
	}
}

func TestAptOlderWithFlagAndAbsentInstalls(t *testing.T) {
	var buf strings.Builder
	d := deps.Deps{
		AptCandidateVersion: func(_ context.Context, _ string) (string, error) {
			return "5.0.0", nil
		},
		IsAbsent:            func() bool { return true },
		AcceptPodmanVersion: true,
		HasTerminal:         func() bool { return false },
		Out:                 newAcceptOut(&buf),
	}

	_, err := d.Make(context.Background(), []pins.Item{aptReleaseItem("5.4.2")}, "", nil)
	var refusal *deps.InstallRefusal
	if !errors.As(err, &refusal) {
		t.Fatalf("Make (apt older, absent, no terminal): want InstallRefusal (needs approval), got %v", err)
	}
}
