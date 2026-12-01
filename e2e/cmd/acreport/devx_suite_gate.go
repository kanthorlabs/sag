package main

import (
	"slices"

	"github.com/kanthorlabs/sag/e2e/devx"
)

const (
	devxScopeAll   = "all"
	devxScopeSuite = "suite"
	noACTestRan    = "no AC test ran"
)

func buildDevxSuiteReport(layer int, phase string, runs []suiteRun, table []devx.ACRow, info reportVersion) devxReport {
	r := buildDevxReport(layer, phase, "", runs, table, info)
	failing := suiteGateFailing(runs, table)
	if err := checkSkeletonPass(runs); err != nil {
		failing = append(failing, devxRequiredSubtest)
	}
	failing = slices.Compact(slices.Sorted(slices.Values(failing)))
	if failing == nil {
		failing = []string{}
	}
	r.Gate.Failing = failing
	r.Gate.Passed = len(failing) == 0
	return r
}

func suiteGateFailing(runs []suiteRun, table []devx.ACRow) []string {
	var failing []string
	ran := 0
	for _, row := range table {
		for _, t := range row.Tests {
			status := findDevxTestStatus(runs, t.Name)
			if status == statusNotImplemented {
				continue
			}
			ran++
			if status != statusPass {
				failing = append(failing, t.Name)
			}
		}
	}
	for _, sr := range runs {
		for key, res := range sr.Run.Tests {
			if res.failed() {
				failing = append(failing, key.Test)
			}
		}
		failing = append(failing, sr.Run.FailedPackages...)
	}
	if ran == 0 {
		failing = append(failing, noACTestRan)
	}
	return failing
}
