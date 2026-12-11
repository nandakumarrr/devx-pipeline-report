# Pipeline report

## Run
## Prerequisites
- Go 1.22 or newer
- No external dependencies
## How to run
Run the application with the sample JSON file:
```sh
go run . sample.json
```
## Testing and validation
Run automated tests:
```sh
go test -v ./...
```
Run static analysis:
```sh
go vet ./...
```
## Build and execute
Build the executable:
```sh
go build -o pipeline-report .
```
Run the executable with the input JSON file:
```sh
./pipeline-report sample.json
```

## Implementation
Decode and validate each job, group by pipeline and stage, calculate wall-clock spans, sort attempts by duration, identify recovered failures, and rank stages by cumulative wall time. Tests cover parallel jobs, retries, ranking, empty input, invalid data and CLI errors.

## Assumptions and decisions

- Input follows the GitLab Jobs API JSON format. Only completed jobs with valid start and finish timestamps are supported. Additional JSON fields are ignored.
- Pipeline and stage durations are calculated from the earliest job start to the latest job finish to account for parallel execution and waiting time. Stages are assumed to run sequentially.
- Jobs with the same pipeline ID, stage and name are considered retry attempts. A failed attempt followed by a successful attempt is reported as a successful retry.
- The stage with the highest cumulative duration across all pipelines is recommended for optimization, assuming equal percentage improvements across stages.
- Invalid input produces a meaningful error message and a non-zero exit code. The tool stops at the first validation error.
- Only the Go standard library is used to keep the solution simple, maintainable and portable.
- Job arrays from multiple GitLab pipelines must be combined into a single JSON file. Retried jobs must be included in the export using `include_retried=true`.

## AI usage
I used AI for implementation references, sample inputs like JSON, tests documentaion and notes, then adapted the input model and tests to GitLab-style JSON.

## Next improvements (priority order)
1. Improve retry detection using unique job identifiers.
2. Separate job execution time from waiting time to provide more accurate optimization recommendations.
3. Support running and pending jobs.
4. Extend automated tests to cover more edge cases.
