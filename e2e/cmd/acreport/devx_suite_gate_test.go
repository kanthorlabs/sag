package main

import (
	"slices"
	"testing"

	"github.com/kanthorlabs/sag/e2e/devx"
)

func userSuitePass() []event {
	return flattenEvents(
		devxFinished("User", "DXAC39_DefaultPath", "pass"),
		devxFinished("User", "DXAC47_RealClaudeCode", "pass"),
		devxFinished("User", "DXAC48_RealPi", "pass"),
	)
}

func TestDevxSuiteGatePassesOnCleanSuite(t *testing.T) {
	user := devxParsed(t, "User", userSuitePass())
	r := buildDevxSuiteReport(10, "B", []suiteRun{user}, devx.ACTable, reportVersion{})
	if !r.Gate.Passed {
		t.Errorf("suite gate failed on a clean User run: failing=%v", r.Gate.Failing)
	}
}

func TestDevxSuiteGateFailsOnFailedACTest(t *testing.T) {
	user := devxParsed(t, "User",
		devxFinished("User", "DXAC39_DefaultPath", "pass"),
		devxFinished("User", "DXAC48_RealPi", "fail"),
	)
	r := buildDevxSuiteReport(10, "B", []suiteRun{user}, devx.ACTable, reportVersion{})
	if r.Gate.Passed || !slices.Contains(r.Gate.Failing, "DXAC48_RealPi") {
		t.Errorf("passed=%v failing=%v, want DXAC48_RealPi failing", r.Gate.Passed, r.Gate.Failing)
	}
}

func TestDevxSuiteGateFailsOnSkippedACTest(t *testing.T) {
	user := devxParsed(t, "User",
		devxFinished("User", "DXAC39_DefaultPath", "pass"),
		devxFinished("User", "DXAC47_RealClaudeCode", "skip"),
	)
	r := buildDevxSuiteReport(10, "B", []suiteRun{user}, devx.ACTable, reportVersion{})
	if r.Gate.Passed || !slices.Contains(r.Gate.Failing, "DXAC47_RealClaudeCode") {
		t.Errorf("passed=%v failing=%v, want DXAC47_RealClaudeCode failing", r.Gate.Passed, r.Gate.Failing)
	}
}

func TestDevxSuiteGateFailsOnGroupSetupFailure(t *testing.T) {
	user := devxParsed(t, "User", []event{
		{Action: "run", Test: "TestDevxUser"},
		{Action: "fail", Test: "TestDevxUser", Elapsed: 0.1},
	})
	r := buildDevxSuiteReport(10, "B", []suiteRun{user}, devx.ACTable, reportVersion{})
	for _, want := range []string{"TestDevxUser", noACTestRan} {
		if !slices.Contains(r.Gate.Failing, want) {
			t.Errorf("failing=%v, want %q in it", r.Gate.Failing, want)
		}
	}
	if r.Gate.Passed {
		t.Error("suite gate passed after a group setup failure")
	}
}

func TestDevxSuiteGateFailsOnTeardownFailure(t *testing.T) {
	user := devxParsed(t, "User", userSuitePass(), []event{
		{Action: "fail", Test: "TestDevxUser", Elapsed: 0.2},
	})
	r := buildDevxSuiteReport(10, "B", []suiteRun{user}, devx.ACTable, reportVersion{})
	if r.Gate.Passed || !slices.Contains(r.Gate.Failing, "TestDevxUser") {
		t.Errorf("passed=%v failing=%v, want TestDevxUser failing", r.Gate.Passed, r.Gate.Failing)
	}
}

func TestDevxSuiteGateRequiresMainSkeleton(t *testing.T) {
	main := devxParsed(t, "Main", devxFinished("Main", "DXAC01_Bootstrap", "pass"))
	r := buildDevxSuiteReport(10, "B", []suiteRun{main}, devx.ACTable, reportVersion{})
	if r.Gate.Passed || !slices.Contains(r.Gate.Failing, devxRequiredSubtest) {
		t.Errorf("passed=%v failing=%v, want %s failing", r.Gate.Passed, r.Gate.Failing, devxRequiredSubtest)
	}
}

func TestDevxScopeArgument(t *testing.T) {
	for _, scope := range []string{devxScopeAll, devxScopeSuite} {
		if err := checkDevxArgs(10, "B", scope, "out", 0); err != nil {
			t.Errorf("scope %q: %v", scope, err)
		}
	}
	if err := checkDevxArgs(10, "B", "User", "out", 0); err == nil {
		t.Error("scope User: want an error")
	}
}
