package testjson

import (
	"fmt"
	"sort"
)

// Outcome describes the final result of a single test case after considering
// every run recorded in an Execution.
type Outcome string

const (
	// OutcomePassed indicates the test passed and never failed.
	OutcomePassed Outcome = "passed"
	// OutcomeFailed indicates the test failed and did not pass on a later run.
	OutcomeFailed Outcome = "failed"
	// OutcomeSkipped indicates the test was skipped and never failed.
	OutcomeSkipped Outcome = "skipped"
	// OutcomeRecovered indicates the test failed, and then passed on a later
	// run. These tests are sometimes called flaky tests.
	OutcomeRecovered Outcome = "recovered"
)

// TestIdentity uniquely identifies a test case within a package. It is used to
// combine the results of multiple runs of the same test.
type TestIdentity struct {
	Package string
	Test    TestName
}

// Identity returns the TestIdentity for the test case.
func (c TestCase) Identity() TestIdentity {
	return TestIdentity{Package: c.Package, Test: c.Test}
}

// Conclusion is the final result of a single test case after considering every
// run recorded in an Execution.
type Conclusion struct {
	// TestCase is the last observed test case for the test. For a recovered
	// test it is the run where the test passed.
	TestCase
	// Outcome is the final result of the test.
	Outcome Outcome
	// FailedAttempts are the failed test cases observed for the test, in the
	// order they were recorded. It is empty when the test never failed.
	FailedAttempts []TestCase
}

// LastFailedAttempt returns the most recent failed attempt for the test. The
// second value is false when the test never failed.
func (c Conclusion) LastFailedAttempt() (TestCase, bool) {
	if len(c.FailedAttempts) == 0 {
		return TestCase{}, false
	}
	return c.FailedAttempts[len(c.FailedAttempts)-1], true
}

// RecoveredPolicy controls how tests that failed and then passed on a later
// run are treated by the summary, the JUnit XML report, the exit status, and
// the post-run hook.
type RecoveredPolicy int

const (
	// RecoveredPolicyIgnore keeps the historical behaviour: every failed
	// attempt is reported as a failure, even when a later run passed.
	RecoveredPolicyIgnore RecoveredPolicy = iota
	// RecoveredPolicyAllow treats a recovered test as passing. Recovered tests
	// remain visible in the summary and the JUnit XML report.
	RecoveredPolicyAllow
	// RecoveredPolicyReject treats a recovered test as a failure, and causes
	// the run to exit with a non-zero status.
	RecoveredPolicyReject
)

// String returns the string representation of the policy.
func (p RecoveredPolicy) String() string {
	switch p {
	case RecoveredPolicyAllow:
		return "allow"
	case RecoveredPolicyReject:
		return "reject"
	default:
		return "ignore"
	}
}

// ParseRecoveredPolicy parses a RecoveredPolicy from its string value.
func ParseRecoveredPolicy(value string) (RecoveredPolicy, error) {
	switch value {
	case "ignore":
		return RecoveredPolicyIgnore, nil
	case "allow":
		return RecoveredPolicyAllow, nil
	case "reject":
		return RecoveredPolicyReject, nil
	default:
		return RecoveredPolicyIgnore, fmt.Errorf(
			"invalid recovered policy %q, must be one of: ignore, allow, reject", value)
	}
}

// Conclusions returns one Conclusion for each distinct test case across all
// runs in the Execution. Package-level failures (ex: a panic in TestMain) are
// not included.
func (e *Execution) Conclusions() []Conclusion {
	if e == nil {
		return nil
	}
	var result []Conclusion //nolint:prealloc
	for _, name := range sortedKeys(e.packages) {
		result = append(result, e.packages[name].Conclusions()...)
	}
	return result
}

type conclusionState struct {
	lastPass TestCase
	lastFail TestCase
	lastSkip TestCase
	hasPass  bool
	hasFail  bool
	hasSkip  bool
	failures []TestCase
}

// Conclusions returns one Conclusion for each distinct test case in the
// package, combining every run recorded for the test. Conclusions are ordered
// by the ID of their last observed test case.
func (p *Package) Conclusions() []Conclusion {
	type observed struct {
		tc     TestCase
		action Action
	}
	all := make([]observed, 0, len(p.Passed)+len(p.Failed)+len(p.Skipped))
	for _, tc := range p.Passed {
		all = append(all, observed{tc: tc, action: ActionPass})
	}
	for _, tc := range p.Failed {
		all = append(all, observed{tc: tc, action: ActionFail})
	}
	for _, tc := range p.Skipped {
		all = append(all, observed{tc: tc, action: ActionSkip})
	}
	sort.SliceStable(all, func(i int, j int) bool {
		return all[i].tc.ID < all[j].tc.ID
	})

	names := make([]TestName, 0, len(all))
	states := make(map[TestName]*conclusionState)
	for _, item := range all {
		state, ok := states[item.tc.Test]
		if !ok {
			state = &conclusionState{}
			states[item.tc.Test] = state
			names = append(names, item.tc.Test)
		}

		switch item.action {
		case ActionPass:
			state.hasPass = true
			state.lastPass = item.tc
		case ActionFail:
			state.hasFail = true
			state.lastFail = item.tc
			state.failures = append(state.failures, item.tc)
		case ActionSkip:
			state.hasSkip = true
			state.lastSkip = item.tc
		}
	}

	result := make([]Conclusion, 0, len(names))
	for _, name := range names {
		state := states[name]
		conclusion := Conclusion{
			Outcome:        conclusionOutcome(state),
			FailedAttempts: state.failures,
		}
		switch conclusion.Outcome {
		case OutcomeRecovered, OutcomePassed:
			conclusion.TestCase = state.lastPass
		case OutcomeFailed:
			conclusion.TestCase = state.lastFail
		case OutcomeSkipped:
			conclusion.TestCase = state.lastSkip
		}
		result = append(result, conclusion)
	}
	sort.SliceStable(result, func(i int, j int) bool {
		return result[i].ID < result[j].ID
	})
	return result
}

// conclusionOutcome determines the final outcome from the order of the
// terminal events. A failure followed by a later pass is a recovery. A pass
// followed by a later failure is a failure.
func conclusionOutcome(state *conclusionState) Outcome {
	switch {
	case state.hasFail && state.hasPass && state.lastPass.ID > state.lastFail.ID:
		return OutcomeRecovered
	case state.hasFail:
		return OutcomeFailed
	case state.hasPass:
		return OutcomePassed
	case state.hasSkip:
		return OutcomeSkipped
	default:
		return OutcomeFailed
	}
}

// Recovered returns the tests that failed and then passed on a later run.
//
// A parent test that recovered only because one of its subtests recovered is
// omitted from the result, so that nested tests are not counted twice. Use
// Conclusions to get the outcome of every test case.
func (e *Execution) Recovered() []Conclusion {
	if e == nil {
		return nil
	}
	conclusions := e.Conclusions()
	recovered := make([]Conclusion, 0, len(conclusions))
	for _, conclusion := range conclusions {
		if conclusion.Outcome == OutcomeRecovered {
			recovered = append(recovered, conclusion)
		}
	}
	return uniqueConclusions(recovered)
}

// uniqueConclusions removes parent tests when one of their subtests is also in
// the list, mirroring FilterFailedUnique.
func uniqueConclusions(conclusions []Conclusion) []Conclusion {
	if len(conclusions) == 0 {
		return nil
	}
	byIdentity := make(map[TestIdentity]Conclusion, len(conclusions))
	testCases := make([]TestCase, 0, len(conclusions))
	for _, conclusion := range conclusions {
		byIdentity[conclusion.Identity()] = conclusion
		testCases = append(testCases, conclusion.TestCase)
	}
	result := make([]Conclusion, 0, len(conclusions))
	for _, tc := range FilterFailedUnique(testCases) {
		result = append(result, byIdentity[tc.Identity()])
	}
	return result
}

// Report is the complete conclusion of an Execution. It is the single source
// of truth consumed by the summary, the JUnit XML report, the exit status, and
// the post-run hook.
type Report struct {
	// Policy used to interpret tests that failed and then passed on a later
	// run.
	Policy RecoveredPolicy
	// Failed are the test cases that remain failures under Policy. A parent
	// test is removed when one of its subtests failed, so that each failure is
	// counted once. Package-level failures (ex: a panic in TestMain) are
	// included as a TestCase with an empty Test.
	//
	// When Policy is RecoveredPolicyIgnore every failed attempt is included,
	// preserving the historical behaviour.
	Failed []Conclusion
	// Recovered are the tests that failed and then passed on a later run. A
	// parent test is removed when one of its subtests recovered. It is empty
	// when Policy is RecoveredPolicyIgnore.
	Recovered []Conclusion
}

// Report returns the complete conclusion of the Execution, applying policy to
// tests that failed and then passed on a later run.
func (e *Execution) Report(policy RecoveredPolicy) Report {
	report := Report{Policy: policy}
	if e == nil {
		return report
	}

	if policy == RecoveredPolicyIgnore {
		// Preserve the historical output for CIs that have not enabled a
		// policy: every failed attempt is a failure.
		for _, tc := range e.Failed() {
			report.Failed = append(report.Failed, Conclusion{
				TestCase: tc,
				Outcome:  OutcomeFailed,
			})
		}
		return report
	}

	var failed []Conclusion    //nolint:prealloc
	var recovered []Conclusion //nolint:prealloc
	for _, name := range sortedKeys(e.packages) {
		pkg := e.packages[name]
		if pkg.TestMainFailed() {
			failed = append(failed, Conclusion{
				TestCase: TestCase{Package: name},
				Outcome:  OutcomeFailed,
			})
		}
		for _, conclusion := range pkg.Conclusions() {
			switch conclusion.Outcome {
			case OutcomeFailed:
				failed = append(failed, conclusion)
			case OutcomeRecovered:
				recovered = append(recovered, conclusion)
			}
		}
	}

	report.Failed = uniqueConclusions(failed)
	report.Recovered = uniqueConclusions(recovered)
	return report
}

// FailureCount returns the number of failures under the policy. A recovered
// test is counted as a failure when Policy is RecoveredPolicyReject.
func (r Report) FailureCount() int {
	if r.Policy == RecoveredPolicyReject {
		return len(r.Failed) + len(r.Recovered)
	}
	return len(r.Failed)
}

// RecoveredCount returns the number of tests that failed and then passed on a
// later run, without counting a parent test twice.
func (r Report) RecoveredCount() int {
	return len(r.Recovered)
}

// FailedTestCases returns the failed test cases in the report.
func (r Report) FailedTestCases() []TestCase {
	result := make([]TestCase, 0, len(r.Failed))
	for _, conclusion := range r.Failed {
		result = append(result, conclusion.TestCase)
	}
	return result
}

// RecoveredTestCases returns the recovered test cases in the report.
func (r Report) RecoveredTestCases() []TestCase {
	result := make([]TestCase, 0, len(r.Recovered))
	for _, conclusion := range r.Recovered {
		result = append(result, conclusion.TestCase)
	}
	return result
}

// FailedForPackage returns the failed conclusions for a single package,
// excluding package-level failures.
func (r Report) FailedForPackage(name string) []Conclusion {
	result := make([]Conclusion, 0, len(r.Failed))
	for _, conclusion := range r.Failed {
		if conclusion.Package != name || conclusion.Test.Name() == "" {
			continue
		}
		result = append(result, conclusion)
	}
	return result
}

// RecoveredForPackage returns the recovered conclusions for a single package.
func (r Report) RecoveredForPackage(name string) []Conclusion {
	result := make([]Conclusion, 0, len(r.Recovered))
	for _, conclusion := range r.Recovered {
		if conclusion.Package == name {
			result = append(result, conclusion)
		}
	}
	return result
}
