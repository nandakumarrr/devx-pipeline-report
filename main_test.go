package main

import (
	"bytes"
	"os"
	"strings"
	"testing"
	"time"
)

// TestSample verifies the complete analysis using two sample GitLab pipelines.
func TestSample(t *testing.T) {
	// Open the sample input and release the file when the test finishes.
	f, e := os.Open("sample.json")
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	// Parse and validate the sample jobs.
	j, e := readJobs(f)
	if e != nil {
		t.Fatal(e)
	}
	// Verify pipeline and parallel stage durations.
	a := analyze(j)
	if len(a.Pipelines) != 2 || a.Pipelines["101"].Span.duration() != 22*time.Minute || a.Pipelines["101"].Stages["build"].duration() != 8*time.Minute {
		t.Fatal("incorrect pipeline or parallel stage duration")
	}
	// Verify slow jobs, failures, successful retries and cumulative stage time.
	if len(a.Slowest) != 5 || a.Slowest[0].duration() != 12*time.Minute || len(a.Failed) != 1 || len(a.Recovered) != 1 || a.StageTotals["test"] != 24*time.Minute {
		t.Fatal("incorrect analysis")
	}
	var out bytes.Buffer
	// Check that the report recommends optimizing the test stage.
	report(&out, a)
	if !strings.Contains(out.String(), "Prioritize test") {
		t.Fatal(out.String())
	}
}

// TestInvalid checks that malformed or unsupported input produces useful errors.
func TestInvalid(t *testing.T) {
	// Use a valid job as the baseline for constructing invalid inputs.
	valid := `{"pipeline":{"id":1},"name":"build","stage":"build","status":"success","started_at":"2026-01-01T10:00:00Z","finished_at":"2026-01-01T10:01:00Z"}`
	// Run each invalid input and check the expected error message fragment.
	for _, tc := range []struct{ input, want string }{{"null", "array"}, {"[", "JSON"}, {"[{}]", "job[0]"}, {"[" + strings.Replace(valid, `"id":1`, `"id":0`, 1) + "]", "pipeline.id"}, {"[" + strings.Replace(valid, `"id":1`, `"id":"1"`, 1) + "]", "job[0]"}, {"[" + strings.Replace(valid, "10:01:00", "09:01:00", 1) + "]", "precedes"}, {"[" + strings.Replace(valid, "success", "unknown", 1) + "]", "status"}, {"[] []", "unexpected"}} {
		_, e := readJobs(strings.NewReader(tc.input))
		if e == nil || !strings.Contains(e.Error(), tc.want) {
			t.Errorf("%s: %v", tc.input, e)
		}
	}
}

// TestCLI verifies exit codes for missing arguments, missing files and valid input.
func TestCLI(t *testing.T) {
	var out, errs bytes.Buffer
	if run(nil, &out, &errs) == 0 || run([]string{"missing.json"}, &out, &errs) == 0 {
		t.Fatal("expected failure")
	}
	if run([]string{"sample.json"}, &out, &errs) != 0 {
		t.Fatal(errs.String())
	}
}

// TestEmpty verifies that an empty job array is accepted and reported safely.
func TestEmpty(t *testing.T) {
	j, e := readJobs(strings.NewReader("[]"))
	if e != nil {
		t.Fatal(e)
	}
	var out bytes.Buffer
	report(&out, analyze(j))
	if !strings.Contains(out.String(), "No stages") {
		t.Fatal(out.String())
	}
}
