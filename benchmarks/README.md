# AdaptiveLoad performance benchmarks

## Complete run on Windows PowerShell

From the repository root with Go 1.25 or newer installed, run the following. No proxy or mock instances need to be started separately. Run the suite by itself to avoid competing builds, tests, or benchmark runs.

```powershell
go version
New-Item -ItemType Directory -Force .\bin | Out-Null
go build -o .\bin\mockserver.exe ./cmd/mockserver
go build -o .\bin\loadgen.exe ./cmd/loadgen
$run = Join-Path '.\benchmarks\results' (Get-Date -Format 'yyyyMMdd-HHmmss-fff')
.\bin\loadgen.exe suite -mock .\bin\mockserver.exe -out $run -rate 80 -concurrency 32 -duration 2s -warmup 400ms -timeout 500ms -repetitions 5
Get-Content -Encoding UTF8 (Join-Path $run 'report.md')
```

The reference profile runs 90 trials. Each trial starts three mock processes on loopback ports and a new instance of the actual proxy handler in the load generator process. It loads the exact YAML saved with that trial, waits for all three backends to become healthy, warms the proxy and connection pools, drains warm-up requests, and then measures a fixed arrival window. Fresh instances reset health, routing history, circuits, and in-flight counters before the next trial. Strategy order rotates by repetition and workload. The suite runs one trial at a time.

The template sends 80 scheduled requests per second with at most 32 active client requests. Suite durations are whole seconds of at least two seconds and warm-up is positive. Use a longer `-duration` and more repetitions for a longer observation window. The two-second profile keeps a full comparison practical and is sensitive to short-lived effects.

Press Ctrl+C to cancel the suite and stop its mock processes. Completed trial files remain available for inspection. The combined report is written after all trials finish.

## Workloads

| Workload | Regular responses | Fault or traffic pattern |
| --- | --- | --- |
| `equal` | 8 ms on all three mocks | Steady arrivals |
| `slow_backend` | 8 ms, 8 ms, 60 ms | Steady arrivals |
| `unequal_capacity` | 55 ms per response | One, three, and six concurrent response slots. Further requests wait in the mock until a slot or cancellation |
| `terminated` | 8 ms on all three mocks | Force-terminate backend 3 after 25% of the measurement window |
| `bursty` | 8 ms on all three mocks | Send each second's arrivals in the first 500 ms and then pause |
| `recovery` | 8 ms on all three mocks | Make backend 3 return 503 to regular requests and probes at 25%, then restore 200 at 55% |

Mock health probes bypass the capacity semaphore and simulated delay. The recovery scenario uses the existing file-driven status flags. Fault timings are relative to the start of measurement and run concurrently with the arrivals. The workload schedule and strategy order are deterministic, so no random seed is needed.

## Standalone load generation

Start an HTTP service, then point the generator at it. Omit `-json` to write JSON to standard output. Use `-burst` to turn on the suite's half-second burst pattern.

```powershell
New-Item -ItemType Directory -Force .\benchmarks\results | Out-Null
.\bin\loadgen.exe -url http://127.0.0.1:8080/demo -rate 80 -concurrency 32 -duration 10s -warmup 2s -timeout 500ms -json .\benchmarks\results\single.json -csv .\benchmarks\results\single.csv
```

Arrivals follow an absolute schedule. The client drops slots when its concurrency cap is full or the scheduler is at least one active inter-arrival interval late. It does not send a catch-up burst or wait for an earlier request to finish. Scheduled requests equal started requests plus both kinds of drops. Every started request has a terminal outcome. Completion counts include timeouts, failures and the bounded drain after the arrival window.

End-to-end latency runs from dispatch through reading the full response body or reaching a terminal error. Fixed-size logarithmic histograms report nearest-rank upper bucket bounds at roughly 6.25% relative resolution above the finest buckets. Both all-started and successful-only percentiles are exported. A result with no samples exports zero percentiles. Error rate is failed divided by completed requests. Unserved rate includes client-side drops and is one minus successful divided by scheduled requests. Achieved throughput counts successful requests that complete within the measurement window divided by its duration. Successful requests completed during the drain still count in the trial totals.

## Results and interpretation

The [Windows reference report](reference/windows-local/report.md) records a completed run of the command above. Its [trial CSV](reference/windows-local/trials.csv), [fault CSV](reference/windows-local/faults.csv), and [environment metadata](reference/windows-local/environment.json) accompany the report. The full local run also retains individual JSON and exact YAML in `benchmarks/results/windows-local`. Each new suite run writes its own complete artifact set.

- `environment.json` records machine information, Go version, effective Go runtime and generator limits, and workload definitions.
- Each trial writes its exact proxy YAML and JSON result. `trials.json` and `trials.csv` combine the trial summaries.
- `faults.csv` includes the injection, first observed client failure, circuit opening when observed, last assignment before exclusion, restoration, and first resumed traffic indicators. Null JSON values and empty CSV fields mean an event was unobserved or did not apply. The observer samples proxy diagnostics every 10 ms. The last-assignment timestamp comes from the proxy, while health exclusion and resumed traffic are timestamped at the observation. Detection and routing convergence therefore measure different things.
- An upstream 503 carries the mock's backend identity. The generator classifies a 503 with the proxy's `no backend available` body and no mock identity as a no-backend rejection. Those rejections have a separate counter from other client errors before active-health detection. The six workloads intentionally fault only one backend, so it is possible to observe no such rejections.
- `report.md` compares per-trial means and sample standard deviations by workload. The P95 comparison uses successful responses, so consider error and unserved rates before interpreting a latency difference. The benchmark does not isolate host scheduling or networking overhead and cannot establish performance on a distributed deployment.
