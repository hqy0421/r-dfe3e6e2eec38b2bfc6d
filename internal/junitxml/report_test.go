package junitxml

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path"
	"runtime"
	"strings"
	"testing"
	"time"

	"gotest.tools/gotestsum/testjson"
	"gotest.tools/v3/assert"
	"gotest.tools/v3/golden"
)

func TestWrite(t *testing.T) {
	out := new(bytes.Buffer)
	exec := createExecution(t, testjson.ScanConfig{
		Stdout: readTestData(t, "go-test-json.out"),
		Stderr: readTestData(t, "go-test-json.err"),
	})

	t.Setenv("GOVERSION", "go7.7.7")
	err := Write(out, exec, Config{
		ProjectName:     "test",
		customTimestamp: new(time.Time).Format(time.RFC3339),
		customElapsed:   "2.1",
	})
	assert.NilError(t, err)
	golden.Assert(t, out.String(), "junitxml-report.golden")
}

func TestWrite_HideEmptyPackages(t *testing.T) {
	out := new(bytes.Buffer)
	exec := createExecution(t, testjson.ScanConfig{
		Stdout: readTestData(t, "go-test-json.out"),
		Stderr: readTestData(t, "go-test-json.err"),
	})

	t.Setenv("GOVERSION", "go7.7.7")
	err := Write(out, exec, Config{
		ProjectName:       "test",
		HideEmptyPackages: true,
		customTimestamp:   new(time.Time).Format(time.RFC3339),
		customElapsed:     "2.1",
	})
	assert.NilError(t, err)
	golden.Assert(t, out.String(), "junitxml-report-skip-empty.golden")
}

func TestWrite_HideSkippedTests(t *testing.T) {
	out := new(bytes.Buffer)
	exec := createExecution(t, testjson.ScanConfig{
		Stdout: readTestData(t, "go-test-json.out"),
		Stderr: readTestData(t, "go-test-json.err"),
	})

	t.Setenv("GOVERSION", "go7.7.7")
	err := Write(out, exec, Config{
		ProjectName:      "test",
		HideSkippedTests: true,
		customTimestamp:  new(time.Time).Format(time.RFC3339),
		customElapsed:    "2.1",
	})
	assert.NilError(t, err)
	golden.Assert(t, out.String(), "junitxml-report-hide-skipped-tests.golden")
}

func TestWrite_WithAttributes(t *testing.T) {
	out := new(bytes.Buffer)
	exec := createExecution(t, testjson.ScanConfig{
		Stdout: readTestData(t, "go-test-json-with-attributes.out"),
	})

	t.Setenv("GOVERSION", "go7.7.7")
	err := Write(out, exec, Config{
		ProjectName:     "test",
		customTimestamp: new(time.Time).Format(time.RFC3339),
		customElapsed:   "2.1",
	})
	assert.NilError(t, err)
	golden.Assert(t, out.String(), "junitxml-report-tc-with-attributes.golden")
}

func createExecution(t *testing.T, config testjson.ScanConfig) *testjson.Execution {
	exec, err := testjson.ScanTestOutput(config)
	assert.NilError(t, err)
	return exec
}

func readTestData(t *testing.T, inputFile string) io.Reader {
	raw, err := os.ReadFile(path.Join("../../testjson/testdata/input/", inputFile))
	assert.NilError(t, err)
	return bytes.NewReader(raw)
}

func TestGoVersion(t *testing.T) {
	t.Run("unknown", func(t *testing.T) {
		t.Setenv("PATH", "/bogus")
		assert.Equal(t, goVersion(), "unknown")
	})

	t.Run("current version", func(t *testing.T) {
		expected := fmt.Sprintf("%s %s/%s", runtime.Version(), runtime.GOOS, runtime.GOARCH)
		assert.Equal(t, goVersion(), expected)
	})
}

func Test_encodeAttributes(t *testing.T) {
	tests := []struct {
		name       string
		attributes map[string]string
		want       *JUnitProperties
	}{
		{
			name:       "should handle empty attributes",
			attributes: nil,
			want:       nil,
		},
		{
			name: "should encode attributes",
			attributes: map[string]string{
				"hello": "world",
			},
			want: &JUnitProperties{Properties: []JUnitProperty{
				{Name: "hello", Value: "world"},
			}},
		},
		{
			name: "should encode attributes in order",
			attributes: map[string]string{
				"a": "1",
				"d": "4",
				"c": "3",
				"b": "2",
				"e": "5",
			},
			want: &JUnitProperties{Properties: []JUnitProperty{
				{Name: "a", Value: "1"},
				{Name: "b", Value: "2"},
				{Name: "c", Value: "3"},
				{Name: "d", Value: "4"},
				{Name: "e", Value: "5"},
			}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := encodeAttributes(tt.attributes)
			assert.DeepEqual(t, tt.want, got)
		})
	}
}

const (
	flakyPkg       = "example.com/flaky"
	flakyTest      = "TestFailsRarely"
	alwaysFailTest = "TestAlwaysFails"
)

// flakyRerunExecution scans the same tests twice: once where flakyTest fails,
// and once where it passes, mirroring what --rerun-fails does.
func flakyRerunExecution(t *testing.T, policy testjson.RecoveredPolicy) JUnitTestSuites {
	t.Helper()
	failRun := strings.Join([]string{
		flakyEvent("fail", flakyTest),
		flakyEvent("fail", alwaysFailTest),
		packageEvent("fail"),
	}, "")
	passRun := strings.Join([]string{
		flakyEvent("pass", flakyTest),
		flakyEvent("fail", alwaysFailTest),
		packageEvent("fail"),
	}, "")

	exec := createExecution(t, testjson.ScanConfig{Stdout: strings.NewReader(failRun)})
	_, err := testjson.ScanTestOutput(testjson.ScanConfig{
		Execution: exec,
		RunID:     1,
		Stdout:    strings.NewReader(passRun),
	})
	assert.NilError(t, err)

	t.Setenv("GOVERSION", "go7.7.7")
	return generate(exec, Config{
		ProjectName:     "test",
		RecoveredPolicy: policy,
		customTimestamp: new(time.Time).Format(time.RFC3339),
		customElapsed:   "2.1",
	})
}

func flakyEvent(action, test string) string {
	return fmt.Sprintf(`{"Action":%q,"Package":%q,"Test":%q,"Elapsed":0}`+"\n", action, flakyPkg, test)
}

func packageEvent(action string) string {
	return fmt.Sprintf(`{"Action":%q,"Package":%q,"Elapsed":0.001}`+"\n", action, flakyPkg)
}

func findTestCase(suites JUnitTestSuites, name string) JUnitTestCase {
	for _, suite := range suites.Suites {
		for _, tc := range suite.TestCases {
			if tc.Name == name {
				return tc
			}
		}
	}
	return JUnitTestCase{}
}

func TestGenerate_RecoveredPolicy(t *testing.T) {
	t.Run("ignore reports the failed attempt", func(t *testing.T) {
		suites := flakyRerunExecution(t, testjson.RecoveredPolicyIgnore)
		assert.Equal(t, suites.Failures, 3)
		tc := findTestCase(suites, flakyTest)
		assert.Assert(t, tc.Failure != nil)
		assert.Assert(t, tc.FlakyFailure == nil)
	})

	t.Run("allow reports a flaky failure", func(t *testing.T) {
		suites := flakyRerunExecution(t, testjson.RecoveredPolicyAllow)
		assert.Equal(t, suites.Failures, 1)
		tc := findTestCase(suites, flakyTest)
		assert.Assert(t, tc.Failure == nil)
		assert.Assert(t, tc.FlakyFailure != nil)
		assert.Equal(t, tc.FlakyFailure.Message, "Recovered")
		assert.Equal(t, tc.FlakyFailure.Type, "recovered")
	})

	t.Run("reject reports a failure", func(t *testing.T) {
		suites := flakyRerunExecution(t, testjson.RecoveredPolicyReject)
		assert.Equal(t, suites.Failures, 2)
		tc := findTestCase(suites, flakyTest)
		assert.Assert(t, tc.Failure != nil)
		assert.Assert(t, tc.FlakyFailure == nil)
	})
}

func TestGenerate_RecoveredPolicyDoesNotDuplicatePassed(t *testing.T) {
	suites := flakyRerunExecution(t, testjson.RecoveredPolicyAllow)
	count := 0
	for _, suite := range suites.Suites {
		for _, tc := range suite.TestCases {
			if tc.Name == flakyTest {
				count++
			}
		}
	}
	assert.Equal(t, count, 1, "the recovered test must appear exactly once")
}
