package testjson

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"gotest.tools/v3/assert"
)

// scanRuns scans each JSON stream as a separate run, reusing the same
// Execution, the same way --rerun-fails does.
func scanRuns(t *testing.T, runs ...string) *Execution {
	t.Helper()
	var exec *Execution
	for idx, run := range runs {
		var err error
		exec, err = ScanTestOutput(ScanConfig{
			Stdout:    strings.NewReader(run),
			Execution: exec,
			RunID:     idx,
		})
		assert.NilError(t, err)
	}
	return exec
}

// testEvents returns the events emitted by 'go test -json' for a single test
// with a terminal action.
func testEvents(pkg, name string, action Action) string {
	var output string
	switch action {
	case ActionPass:
		output = fmt.Sprintf("--- PASS: %s (0.00s)\n", name)
	case ActionFail:
		output = fmt.Sprintf("--- FAIL: %s (0.00s)\n", name)
	case ActionSkip:
		output = fmt.Sprintf("--- SKIP: %s (0.00s)\n", name)
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, `{"Action":"run","Package":%q,"Test":%q}`+"\n", pkg, name)
	if output != "" {
		fmt.Fprintf(&sb,
			`{"Action":"output","Package":%q,"Test":%q,"Output":%q}`+"\n",
			pkg, name, output)
	}
	fmt.Fprintf(&sb,
		`{"Action":%q,"Package":%q,"Test":%q,"Elapsed":0}`+"\n",
		action, pkg, name)
	return sb.String()
}

// packageEvents returns the package-level terminal event for a run.
func packageEvents(pkg string, action Action) string {
	return fmt.Sprintf(`{"Action":%q,"Package":%q,"Elapsed":0.001}`+"\n", action, pkg)
}

// nestedTestEvents returns the events for a parent test with a single subtest.
// The subtest events come between the parent run and terminal events, matching
// the order emitted by 'go test -json'.
func nestedTestEvents(pkg, parent, sub string, parentAction, subAction Action) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, `{"Action":"run","Package":%q,"Test":%q}`+"\n", pkg, parent)
	sb.WriteString(testEvents(pkg, parent+"/"+sub, subAction))
	parentEvents := testEvents(pkg, parent, parentAction)
	// Drop the run event, it was already written.
	if idx := strings.IndexByte(parentEvents, '\n'); idx >= 0 {
		parentEvents = parentEvents[idx+1:]
	}
	sb.WriteString(parentEvents)
	return sb.String()
}

func TestExecution_Conclusions(t *testing.T) {
	const pkg = "example.com/pkg"
	exec := scanRuns(t,
		testEvents(pkg, "TestPassed", ActionPass)+
			testEvents(pkg, "TestSkipped", ActionSkip)+
			testEvents(pkg, "TestFailed", ActionFail)+
			packageEvents(pkg, ActionFail))

	outcomes := make(map[string]Outcome)
	failedAttempts := make(map[string]int)
	for _, conclusion := range exec.Conclusions() {
		outcomes[conclusion.Test.Name()] = conclusion.Outcome
		failedAttempts[conclusion.Test.Name()] = len(conclusion.FailedAttempts)
	}

	assert.DeepEqual(t, outcomes, map[string]Outcome{
		"TestPassed":  OutcomePassed,
		"TestSkipped": OutcomeSkipped,
		"TestFailed":  OutcomeFailed,
	})
	assert.DeepEqual(t, failedAttempts, map[string]int{
		"TestPassed":  0,
		"TestSkipped": 0,
		"TestFailed":  1,
	})
}

func TestExecution_Conclusions_Recovered(t *testing.T) {
	const pkg = "example.com/pkg"
	exec := scanRuns(t,
		testEvents(pkg, "TestFlaky", ActionFail)+
			testEvents(pkg, "TestAlwaysFails", ActionFail)+
			packageEvents(pkg, ActionFail),
		testEvents(pkg, "TestFlaky", ActionPass)+
			testEvents(pkg, "TestAlwaysFails", ActionFail)+
			packageEvents(pkg, ActionFail))

	conclusions := make(map[string]Conclusion)
	for _, conclusion := range exec.Conclusions() {
		conclusions[conclusion.Test.Name()] = conclusion
	}

	flaky := conclusions["TestFlaky"]
	assert.Equal(t, flaky.Outcome, OutcomeRecovered)
	assert.Equal(t, len(flaky.FailedAttempts), 1)
	assert.Equal(t, flaky.RunID, 1, "recovered test should report the run that passed")
	lastFailed, ok := flaky.LastFailedAttempt()
	assert.Assert(t, ok)
	assert.Equal(t, lastFailed.RunID, 0)

	alwaysFails := conclusions["TestAlwaysFails"]
	assert.Equal(t, alwaysFails.Outcome, OutcomeFailed)
	assert.Equal(t, len(alwaysFails.FailedAttempts), 2)

	recovered := exec.Recovered()
	assert.Equal(t, len(recovered), 1)
	assert.Equal(t, recovered[0].Test.Name(), "TestFlaky")
}

func TestExecution_Report_RecoveredPolicy(t *testing.T) {
	const pkg = "example.com/pkg"
	exec := scanRuns(t,
		testEvents(pkg, "TestFlaky", ActionFail)+
			testEvents(pkg, "TestAlwaysFails", ActionFail)+
			packageEvents(pkg, ActionFail),
		testEvents(pkg, "TestFlaky", ActionPass)+
			testEvents(pkg, "TestAlwaysFails", ActionFail)+
			packageEvents(pkg, ActionFail))

	t.Run("ignore preserves every failed attempt", func(t *testing.T) {
		report := exec.Report(RecoveredPolicyIgnore)
		assert.Equal(t, report.FailureCount(), 3)
		assert.Equal(t, report.RecoveredCount(), 0)
		// TestFlaky failed on the first run, so it is still a failure.
		assert.Equal(t, len(report.FailedTestCases()), 3)
	})

	t.Run("allow accepts recovered tests", func(t *testing.T) {
		report := exec.Report(RecoveredPolicyAllow)
		assert.Equal(t, report.FailureCount(), 1)
		assert.Equal(t, report.RecoveredCount(), 1)

		failed := report.FailedTestCases()
		assert.Equal(t, len(failed), 1)
		assert.Equal(t, failed[0].Test.Name(), "TestAlwaysFails")

		recovered := report.RecoveredTestCases()
		assert.Equal(t, len(recovered), 1)
		assert.Equal(t, recovered[0].Test.Name(), "TestFlaky")
		assert.Equal(t, recovered[0].RunID, 1)
	})

	t.Run("reject counts recovered tests as failures", func(t *testing.T) {
		report := exec.Report(RecoveredPolicyReject)
		assert.Equal(t, report.FailureCount(), 2)
		assert.Equal(t, report.RecoveredCount(), 1)
	})
}

func TestExecution_Report_NestedRecovered(t *testing.T) {
	const pkg = "example.com/pkg"
	exec := scanRuns(t,
		nestedTestEvents(pkg, "TestParent", "sub", ActionFail, ActionFail)+
			packageEvents(pkg, ActionFail),
		nestedTestEvents(pkg, "TestParent", "sub", ActionPass, ActionPass)+
			packageEvents(pkg, ActionPass))

	report := exec.Report(RecoveredPolicyAllow)
	// Both the parent and the subtest recovered, but only the subtest is
	// counted, so that nested tests are not counted twice.
	assert.Equal(t, report.RecoveredCount(), 1)
	assert.Equal(t, report.Recovered[0].Test.Name(), "TestParent/sub")
	assert.Equal(t, report.FailureCount(), 0)

	rejectReport := exec.Report(RecoveredPolicyReject)
	assert.Equal(t, rejectReport.FailureCount(), 1)
	assert.Equal(t, rejectReport.RecoveredCount(), 1)
}

func TestExecution_Report_ParentRemainsFailed(t *testing.T) {
	const pkg = "example.com/pkg"
	exec := scanRuns(t,
		nestedTestEvents(pkg, "TestParent", "sub", ActionFail, ActionFail)+
			packageEvents(pkg, ActionFail),
		nestedTestEvents(pkg, "TestParent", "sub", ActionFail, ActionPass)+
			packageEvents(pkg, ActionFail))

	report := exec.Report(RecoveredPolicyAllow)
	assert.Equal(t, report.RecoveredCount(), 1)
	assert.Equal(t, report.Recovered[0].Test.Name(), "TestParent/sub")
	assert.Equal(t, report.FailureCount(), 1)
	assert.Equal(t, report.Failed[0].Test.Name(), "TestParent")
}

func TestExecution_Report_PackageFailure(t *testing.T) {
	const pkg = "example.com/pkg"
	exec := scanRuns(t, packageEvents(pkg, ActionFail))

	report := exec.Report(RecoveredPolicyAllow)
	assert.Equal(t, report.FailureCount(), 1)
	assert.Equal(t, len(report.FailedForPackage(pkg)), 0,
		"package-level failures are not attributed to a test case")
}

func TestReport_FailedForPackage(t *testing.T) {
	exec := scanRuns(t,
		testEvents("example.com/one", "TestFailed", ActionFail)+
			packageEvents("example.com/one", ActionFail)+
			testEvents("example.com/two", "TestFailed", ActionFail)+
			packageEvents("example.com/two", ActionFail),
		testEvents("example.com/one", "TestFailed", ActionPass)+
			packageEvents("example.com/one", ActionPass)+
			testEvents("example.com/two", "TestFailed", ActionFail)+
			packageEvents("example.com/two", ActionFail))

	report := exec.Report(RecoveredPolicyAllow)
	failed := report.FailedForPackage("example.com/two")
	assert.Equal(t, len(failed), 1)
	assert.Equal(t, len(report.RecoveredForPackage("example.com/one")), 1)
	assert.Equal(t, len(report.RecoveredForPackage("example.com/two")), 0)
}

func TestRecoveredPolicy_StringAndParse(t *testing.T) {
	for _, tc := range []struct {
		value    string
		expected RecoveredPolicy
	}{
		{"ignore", RecoveredPolicyIgnore},
		{"allow", RecoveredPolicyAllow},
		{"reject", RecoveredPolicyReject},
	} {
		t.Run(tc.value, func(t *testing.T) {
			policy, err := ParseRecoveredPolicy(tc.value)
			assert.NilError(t, err)
			assert.Equal(t, policy, tc.expected)
			assert.Equal(t, policy.String(), tc.value)
		})
	}

	t.Run("invalid", func(t *testing.T) {
		_, err := ParseRecoveredPolicy("sometimes")
		assert.ErrorContains(t, err, "must be one of: ignore, allow, reject")
	})
}

func TestExecution_Conclusions_Empty(t *testing.T) {
	var exec *Execution
	assert.Assert(t, exec.Conclusions() == nil)
	assert.Assert(t, exec.Recovered() == nil)
	report := exec.Report(RecoveredPolicyAllow)
	assert.Equal(t, report.FailureCount(), 0)
	assert.Equal(t, report.RecoveredCount(), 0)
}

func TestPrintSummaryWithPolicy_Recovered(t *testing.T) {
	patchPkgPathPrefix(t, "example.com")
	const pkg = "example.com/pkg"
	exec := scanRuns(t,
		testEvents(pkg, "TestFlaky", ActionFail)+
			testEvents(pkg, "TestPasses", ActionPass)+
			packageEvents(pkg, ActionFail),
		testEvents(pkg, "TestFlaky", ActionPass)+
			testEvents(pkg, "TestPasses", ActionPass)+
			packageEvents(pkg, ActionPass))

	t.Run("ignore", func(t *testing.T) {
		out := new(bytes.Buffer)
		PrintSummaryWithPolicy(out, exec, SummarizeAll, RecoveredPolicyIgnore)
		assert.Assert(t, !strings.Contains(out.String(), "Recovered"))
		// The historical behaviour reports the failed attempt.
		assert.Assert(t, strings.Contains(out.String(), "TestFlaky"))
	})

	t.Run("allow", func(t *testing.T) {
		out := new(bytes.Buffer)
		PrintSummaryWithPolicy(out, exec, SummarizeAll, RecoveredPolicyAllow)
		actual := out.String()
		assert.Assert(t, strings.Contains(actual, "=== Recovered"))
		assert.Assert(t, strings.Contains(actual, "=== RECOVERED: pkg TestFlaky"))
		assert.Assert(t, strings.Contains(actual, "1 recovered"))
		// The failed attempt must not be listed under Failed.
		failedIdx := strings.Index(actual, "=== Failed")
		recoveredIdx := strings.Index(actual, "=== Recovered")
		if failedIdx >= 0 && recoveredIdx > failedIdx {
			assert.Assert(t, !strings.Contains(actual[failedIdx:recoveredIdx], "TestFlaky"))
		}
	})

	t.Run("reject", func(t *testing.T) {
		out := new(bytes.Buffer)
		PrintSummaryWithPolicy(out, exec, SummarizeAll, RecoveredPolicyReject)
		actual := out.String()
		assert.Assert(t, strings.Contains(actual, "1 failure"))
		assert.Assert(t, strings.Contains(actual, "1 recovered"))
	})
}
