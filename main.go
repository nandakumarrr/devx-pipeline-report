package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
)

// PipelineInfo represents pipeline metadata from the GitLab Jobs API.
type PipelineInfo struct {
	ID int64 `json:"id"`
}

// Job represents a CI/CD job attempt from the GitLab Jobs API.
type Job struct {
	ID       int64        `json:"id"`
	Pipeline PipelineInfo `json:"pipeline"`
	Name     string       `json:"name"`
	Stage    string       `json:"stage"`
	Status   string       `json:"status"`
	Start    time.Time    `json:"started_at"`
	End      time.Time    `json:"finished_at"`
}

// duration returns the elapsed execution time of one job attempt.
func (j Job) duration() time.Duration { return j.End.Sub(j.Start) }

type Span struct{ Start, End time.Time }

// add expands the time span to include a job, keeping the earliest start
// and latest finish so parallel jobs are not counted twice.
func (s Span) add(j Job) Span {
	if s.Start.IsZero() || j.Start.Before(s.Start) {
		s.Start = j.Start
	}
	if s.End.IsZero() || j.End.After(s.End) {
		s.End = j.End
	}
	return s
}

// duration returns the wall-clock time covered by the span, including gaps.
func (s Span) duration() time.Duration { return s.End.Sub(s.Start) }

// readJobs decodes a JSON array and validates every job before analysis.
// Validation errors identify the zero-based index of the invalid job.
func readJobs(r io.Reader) ([]Job, error) {
	var raw []json.RawMessage
	d := json.NewDecoder(r)
	if err := d.Decode(&raw); err != nil {
		return nil, fmt.Errorf("invalid JSON: %w", err)
	}
	if raw == nil {
		return nil, fmt.Errorf("expected a JSON array, not null")
	}
	var extra json.RawMessage
	if err := d.Decode(&extra); err != io.EOF {
		return nil, fmt.Errorf("unexpected content after jobs array")
	}
	jobs := make([]Job, 0, len(raw))
	for i, item := range raw {
		var j Job
		if err := json.Unmarshal(item, &j); err != nil {
			return nil, fmt.Errorf("job[%d]: %w", i, err)
		}
		if j.Pipeline.ID <= 0 {
			return nil, fmt.Errorf("job[%d]: missing or invalid pipeline.id", i)
		}
		for _, field := range []struct{ name, value string }{{"name", j.Name}, {"stage", j.Stage}, {"status", j.Status}} {
			if strings.TrimSpace(field.value) == "" {
				return nil, fmt.Errorf("job[%d]: missing or empty %s", i, field.name)
			}
		}
		switch j.Status {
		case "success", "failed", "canceled", "skipped":
		default:
			return nil, fmt.Errorf("job[%d]: unsupported status %q", i, j.Status)
		}
		if j.Start.IsZero() {
			return nil, fmt.Errorf("job[%d]: missing started_at", i)
		}
		if j.End.IsZero() {
			return nil, fmt.Errorf("job[%d]: missing finished_at", i)
		}
		if j.End.Before(j.Start) {
			return nil, fmt.Errorf("job[%d]: finished_at precedes started_at", i)
		}
		jobs = append(jobs, j)
	}
	return jobs, nil
}

type Pipeline struct {
	Span   Span
	Stages map[string]Span
}
type RetryKey struct{ Pipeline, Stage, Name string }
type Analysis struct {
	Pipelines                  map[string]*Pipeline
	Slowest, Failed, Recovered []Job
	StageTotals                map[string]time.Duration
}

// analyze groups jobs by pipeline and stage, calculates elapsed times,
// identifies failures and successful retries, and selects the five slowest attempts.
// Retries are matched by pipeline, stage and job name in chronological order.
func analyze(jobs []Job) Analysis {
	a := Analysis{Pipelines: map[string]*Pipeline{}, StageTotals: map[string]time.Duration{}}
	attempts := map[RetryKey][]Job{}
	ordered := append([]Job(nil), jobs...)
	sort.SliceStable(ordered, func(i, j int) bool { return ordered[i].Start.Before(ordered[j].Start) })
	for _, j := range ordered {
		pipelineID := strconv.FormatInt(j.Pipeline.ID, 10)
		p := a.Pipelines[pipelineID]
		if p == nil {
			p = &Pipeline{Stages: map[string]Span{}}
			a.Pipelines[pipelineID] = p
		}
		p.Span = p.Span.add(j)
		p.Stages[j.Stage] = p.Stages[j.Stage].add(j)
		if j.Status == "failed" {
			a.Failed = append(a.Failed, j)
		}
		k := RetryKey{pipelineID, j.Stage, j.Name}
		if j.Status == "success" {
			for _, f := range attempts[k] {
				if !j.Start.Before(f.End) {
					a.Recovered = append(a.Recovered, j)
					delete(attempts, k)
					break
				}
			}
		} else if j.Status == "failed" {
			attempts[k] = append(attempts[k], j)
		}
	}
	for _, p := range a.Pipelines {
		for name, s := range p.Stages {
			a.StageTotals[name] += s.duration()
		}
	}
	sort.SliceStable(ordered, func(i, j int) bool { return ordered[i].duration() > ordered[j].duration() })
	if len(ordered) > 5 {
		ordered = ordered[:5]
	}
	a.Slowest = ordered
	return a
}

// keys returns sorted map keys to make report ordering deterministic.
// The generic value type allows reuse with different string-keyed maps.
func keys[V any](m map[string]V) []string {
	k := make([]string, 0, len(m))
	for s := range m {
		k = append(k, s)
	}
	sort.Strings(k)
	return k
}

// report writes the analysis as a human-readable report.
// It recommends the stage with the largest cumulative wall-clock duration.
func report(w io.Writer, a Analysis) {
	fmt.Fprintln(w, "PIPELINE REPORT")
	for _, id := range keys(a.Pipelines) {
		p := a.Pipelines[id]
		fmt.Fprintf(w, "Pipeline %s: %s\n", id, p.Span.duration())
		names := keys(p.Stages)
		sort.SliceStable(names, func(i, j int) bool { return p.Stages[names[i]].Start.Before(p.Stages[names[j]].Start) })
		for _, n := range names {
			fmt.Fprintf(w, "  Stage %s: %s\n", n, p.Stages[n].duration())
		}
	}
	// printJobs formats a job list consistently, including empty results.
	printJobs := func(title string, jobs []Job) {
		fmt.Fprintf(w, "\n%s\n", title)
		if len(jobs) == 0 {
			fmt.Fprintln(w, "  None")
		}
		for _, j := range jobs {
			fmt.Fprintf(w, "  %d / %s / %s | %s | %s | %s\n", j.Pipeline.ID, j.Stage, j.Name, j.Status, j.duration(), j.Start.Format(time.RFC3339))
		}
	}
	printJobs("Top 5 slowest jobs", a.Slowest)
	printJobs("Failed attempts (including recovered)", a.Failed)
	printJobs("Successful retries", a.Recovered)
	fmt.Fprintln(w, "\nOptimization priority")
	names := keys(a.StageTotals)
	sort.SliceStable(names, func(i, j int) bool { return a.StageTotals[names[i]] > a.StageTotals[names[j]] })
	if len(names) == 0 {
		fmt.Fprintln(w, "  No stages to analyze")
		return
	}
	for _, n := range names {
		fmt.Fprintf(w, "  %s: %s cumulative stage time\n", n, a.StageTotals[n])
	}
	n := names[0]
	fmt.Fprintf(w, "  Prioritize %s: largest cumulative stage wall time (%s). A uniform 10%% reduction would save approximately %s across these pipelines, assuming sequential stages and unchanged gaps.\n", n, a.StageTotals[n], a.StageTotals[n]/10)
}

// run handles CLI arguments, opens the input, validates jobs and prints the report.
// It returns 0 on success, 1 on input errors and 2 on incorrect usage.
// Injected writers allow output and errors to be tested without a real terminal.
func run(args []string, out, errOut io.Writer) int {
	if len(args) != 1 {
		fmt.Fprintln(errOut, "Usage: pipeline-report <jobs.json>")
		return 2
	}
	f, err := os.Open(args[0])
	if err != nil {
		fmt.Fprintln(errOut, err)
		return 1
	}
	defer f.Close()
	jobs, err := readJobs(f)
	if err != nil {
		fmt.Fprintf(errOut, "%s: %v\n", args[0], err)
		return 1
	}
	report(out, analyze(jobs))
	return 0
}

// main passes command-line arguments and standard streams to run,
// then exits with the returned status code.
func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }
