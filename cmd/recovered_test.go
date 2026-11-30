package cmd

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"gotest.tools/gotestsum/testjson"
	"gotest.tools/v3/assert"
)

func TestRecoveredPolicyValue(t *testing.T) {
	t.Run("default is ignore", func(t *testing.T) {
		value := newRecoveredPolicyValue()
		assert.Equal(t, value.String(), "ignore")
		assert.Equal(t, value.Policy(), testjson.RecoveredPolicyIgnore)
	})
	t.Run("nil policy is ignore", func(t *testing.T) {
		var value *recoveredPolicyValue
		assert.Equal(t, value.Policy(), testjson.RecoveredPolicyIgnore)
	})
	t.Run("parses allow", func(t *testing.T) {
		value := newRecoveredPolicyValue()
		assert.NilError(t, value.Set("allow"))
		assert.Equal(t, value.String(), "allow")
		assert.Equal(t, value.Policy(), testjson.RecoveredPolicyAllow)
	})
	t.Run("parses reject", func(t *testing.T) {
		value := newRecoveredPolicyValue()
		assert.NilError(t, value.Set("reject"))
		assert.Equal(t, value.Policy(), testjson.RecoveredPolicyReject)
	})
	t.Run("rejects invalid value", func(t *testing.T) {
		value := newRecoveredPolicyValue()
		assert.ErrorContains(t, value.Set("bogus"), "must be one of: ignore, allow, reject")
		assert.Equal(t, value.Policy(), testjson.RecoveredPolicyIgnore)
	})
}

// newFlakyExecFromTestData returns an Execution where several tests failed and
// then passed in the same stream, which is how a rerun is recorded.
func newFlakyExecFromTestData(t *testing.T) *testjson.Execution {
	t.Helper()
	f, err := os.Open("testdata/go-test-json-flaky-rerun.out")
	assert.NilError(t, err)
	defer f.Close() //nolint:errcheck

	exec, err := testjson.ScanTestOutput(testjson.ScanConfig{
		Stdout: f,
		Stderr: strings.NewReader(""),
	})
	assert.NilError(t, err)
	return exec
}

func TestFinishRun_RecoveredPolicy(t *testing.T) {
	type testCase struct {
		name        string
		policy      string
		expectedErr string
		recovered   bool
		status      string
	}

	fn := func(t *testing.T, tc testCase) {
		opts := &options{
			recoveredPolicy: newRecoveredPolicyValue(),
			hideSummary:     newHideSummaryValue(),
			stdout:          new(bytes.Buffer),
			stderr:          new(bytes.Buffer),
		}
		assert.NilError(t, opts.recoveredPolicy.Set(tc.policy))

		exec := newFlakyExecFromTestData(t)
		err := finishRun(opts, exec, nil)
		if tc.expectedErr == "" {
			assert.NilError(t, err)
		} else {
			assert.Error(t, err, tc.expectedErr)
		}

		out := opts.stdout.(*bytes.Buffer).String()
		if tc.recovered {
			assert.Assert(t, strings.Contains(out, "RECOVERED"),
				"summary should list recovered tests:\n%s", out)
		} else {
			assert.Assert(t, !strings.Contains(out, "RECOVERED"),
				"summary should not list recovered tests:\n%s", out)
		}
	}

	var testCases = []testCase{
		{
			name:   "ignore keeps existing behaviour",
			policy: "ignore",
		},
		{
			name:      "allow accepts recovered tests",
			policy:    "allow",
			recovered: true,
		},
		{
			name:        "reject fails the run",
			policy:      "reject",
			recovered:   true,
			expectedErr: "exit code 1",
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			fn(t, tc)
		})
	}
}

func TestFinishRun_RecoveredPolicyPreservesExistingError(t *testing.T) {
	opts := &options{
		recoveredPolicy: newRecoveredPolicyValue(),
		hideSummary:     newHideSummaryValue(),
		stdout:          new(bytes.Buffer),
		stderr:          new(bytes.Buffer),
	}
	assert.NilError(t, opts.recoveredPolicy.Set("reject"))

	exec := newFlakyExecFromTestData(t)
	err := finishRun(opts, exec, exitError{num: 2})
	assert.Error(t, err, "exit code 2")
}

func TestPostRunHook_RecoveredPolicy(t *testing.T) {
	command := &commandValue{}
	assert.NilError(t, command.Set("go run ./testdata/postrunhook/main.go"))

	type testCase struct {
		policy          string
		expectedFailed  string
		expectedRecover string
	}
	var testCases = []testCase{
		{policy: "ignore", expectedFailed: "TESTS_FAILED=6", expectedRecover: "TESTS_RECOVERED=0"},
		{policy: "allow", expectedFailed: "TESTS_FAILED=0", expectedRecover: "TESTS_RECOVERED=3"},
		{policy: "reject", expectedFailed: "TESTS_FAILED=3", expectedRecover: "TESTS_RECOVERED=3"},
	}
	for _, tc := range testCases {
		t.Run(tc.policy, func(t *testing.T) {
			buf := new(bytes.Buffer)
			opts := &options{
				postRunHookCmd:  command,
				recoveredPolicy: newRecoveredPolicyValue(),
				stdout:          buf,
				stderr:          new(bytes.Buffer),
			}
			assert.NilError(t, opts.recoveredPolicy.Set(tc.policy))

			assert.NilError(t, postRunHook(opts, newFlakyExecFromTestData(t)))

			out := buf.String()
			assert.Assert(t, strings.Contains(out, tc.expectedFailed), "output:\n%s", out)
			assert.Assert(t, strings.Contains(out, tc.expectedRecover), "output:\n%s", out)
		})
	}
}
