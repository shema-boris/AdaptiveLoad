# AdaptiveLoad

AdaptiveLoad is a configurable Layer 7 HTTP reverse proxy with active health checks, round-robin and adaptive routing, and per-backend circuit breakers.

## Build on Windows PowerShell

Install [Go](https://go.dev/dl/) 1.25 or newer and open a new PowerShell window. Run the following from the repository root.

```powershell
go version
go mod download
New-Item -ItemType Directory -Force bin | Out-Null
go build -o .\bin\mockserver.exe ./cmd/mockserver
go build -o .\bin\proxy.exe ./cmd/proxy
```

## Run the demo

Open four PowerShell windows in the repository root. Run one line in each window. If port 8080 is occupied, change `listen` in `config.yaml` and use that port in the requests below.

```powershell
.\bin\mockserver.exe -listen 127.0.0.1:8081 -id backend-1
.\bin\mockserver.exe -listen 127.0.0.1:8082 -id backend-2 -delay 150ms
.\bin\mockserver.exe -listen 127.0.0.1:8083 -id backend-3
.\bin\proxy.exe -config .\config.yaml
```

In another PowerShell window, wait four seconds for all three backends to pass their first two checks, then send six sequential requests. With no other proxy traffic, expect `backend-1`, `backend-2`, `backend-3`, then the same sequence again.

```powershell
$proxy = 'http://127.0.0.1:8080'
Start-Sleep -Seconds 4
1..6 | ForEach-Object { curl.exe -sS "$proxy/demo?sample=$_" }
curl.exe -i "$proxy/readyz"
```

Stop backend 2 with **Ctrl+C** in its window. A request can get `502` during detection. After two failed probes, only backends 1 and 3 receive requests. The wait below allows for both probes at the sample settings.

```powershell
Start-Sleep -Seconds 7
1..6 | ForEach-Object { curl.exe -sS -w "HTTP %{http_code}\n" "$proxy/demo" }
curl.exe -i "$proxy/readyz"
```

Restart backend 2 in its original window. Wait seven seconds and repeat the six requests. Backend 2 rejoins after two consecutive successful probes.

```powershell
.\bin\mockserver.exe -listen 127.0.0.1:8082 -id backend-2 -delay 150ms
```

For live fault injection without restarting between changes, stop backend 2 and start it with a health status file. Its regular HTTP responses retain the original status and delay. Write a non-2xx status to simulate a failed probe, then write `200` to recover. If the file is unavailable or invalid, the mock's health response is `503`.

```powershell
Set-Content -Encoding ascii .\backend-2-health.txt '200'
.\bin\mockserver.exe -listen 127.0.0.1:8082 -id backend-2 -health-status-file .\backend-2-health.txt
```

From the request window, run each pair in order and repeat the six requests after each wait.

```powershell
Set-Content -Encoding ascii .\backend-2-health.txt '503'
Start-Sleep -Seconds 7
1..6 | ForEach-Object { curl.exe -sS "$proxy/demo" }

Set-Content -Encoding ascii .\backend-2-health.txt '200'
Start-Sleep -Seconds 7
1..6 | ForEach-Object { curl.exe -sS "$proxy/demo" }
```

Use `-health-delay 1s` with the sample configuration to trigger probe timeouts. Use `-health-status 200 -status 503` to keep active probes successful while regular requests fail and eventually open the circuit. Stop all backends and wait seven seconds to see `/readyz` and `/demo` return `503` while `/healthz` returns `200`.

To shut everything down gracefully, press **Ctrl+C** in the proxy window first and wait for it to exit. Then press **Ctrl+C** in each running mock backend window. Each process stops listening and gives active HTTP requests up to 15 seconds to finish before canceling their contexts and closing connections.

## Compare routing strategies and trip a breaker

Stop the services from the previous demo. Start the three mocks below in separate PowerShell windows. Backend 1 has a slow regular response and a fast health probe. Backend 2 reads its regular response status from a file and continues to answer health probes independently.

```powershell
# Window 1
.\bin\mockserver.exe -listen 127.0.0.1:8081 -id backend-1 -delay 2s -health-delay 0s
# Window 2
$statusFile = Join-Path $env:TEMP 'AdaptiveLoad-demo-status.txt'
Set-Content -Encoding ascii $statusFile '200'
.\bin\mockserver.exe -listen 127.0.0.1:8082 -id backend-2 -status-file $statusFile
# Window 3
.\bin\mockserver.exe -listen 127.0.0.1:8083 -id backend-3 -delay 150ms
```

In the proxy window, make a temporary configuration with least-connections routing. Run the proxy with that configuration and give all three mocks time to pass their startup health checks.

```powershell
$demoConfig = Join-Path $env:TEMP 'AdaptiveLoad-demo.yaml'
(Get-Content .\config.yaml -Raw).Replace('strategy: round_robin', 'strategy: least_connections') |
    Set-Content -Encoding ascii $demoConfig
.\bin\proxy.exe -config $demoConfig
```

From the request window, start one request and send the next three while it is still waiting on backend 1. The remaining requests go to the idle backends. Start with a fresh proxy so the first request is assigned to backend 1.

```powershell
$proxy = 'http://127.0.0.1:8080'
$slow = Start-Process curl.exe -ArgumentList '-sS', "$proxy/demo" -NoNewWindow -PassThru
Start-Sleep -Milliseconds 400
1..3 | ForEach-Object { curl.exe -sS "$proxy/demo" }
$slow.WaitForExit()
```

Stop the proxy with **Ctrl+C**, replace `least_connections` with `ewma` in the temporary configuration, and restart it. Wait for startup checks and send nine sequential requests. After sampling each backend, EWMA should favor backend 2. A backend idle for ten seconds becomes eligible for a fresh sample.

```powershell
# Proxy window
(Get-Content $demoConfig -Raw).Replace('strategy: least_connections', 'strategy: ewma') |
    Set-Content -Encoding ascii $demoConfig
.\bin\proxy.exe -config $demoConfig
# Request window
Start-Sleep -Seconds 4
1..9 | ForEach-Object { curl.exe -sS "$proxy/demo" }
```

In the request window, set backend 2's regular status to `500` and send a burst. Under the sample settings three consecutive failures open its circuit. Subsequent requests go to the other backends during the ten-second cooldown. Restore `200`, wait out the cooldown, and send more requests. Two successful trials close the circuit, after which backend 2 can receive normal traffic again.

```powershell
$statusFile = Join-Path $env:TEMP 'AdaptiveLoad-demo-status.txt'
Set-Content -Encoding ascii $statusFile '500'
1..6 | ForEach-Object { curl.exe -sS -w "HTTP %{http_code}\n" "$proxy/demo" }
curl.exe -I http://127.0.0.1:8082/
Set-Content -Encoding ascii $statusFile '200'
Start-Sleep -Seconds 11
1..10 | ForEach-Object { curl.exe -sS -w "HTTP %{http_code}\n" "$proxy/demo" }
```

## Configuration and request handling

- `listen` accepts a DNS name or IP with a numeric port from 1 to 65535, or `:port` to bind all interfaces. Enclose IPv6 addresses in brackets.
- `backends` must contain at least one HTTP or HTTPS origin in selection order. An origin may have an explicit port and an optional trailing slash. Credentials, base paths, queries, and fragments are rejected. The loader also rejects unknown fields, duplicate YAML keys, and additional documents.
- `internal/backend` validates origins, `internal/config` loads YAML, and `internal/balancer` selects and reserves a backend under a short lock. Least connections counts active HTTP requests, including multiplexed streams. Equal scores rotate in configured order.
- `internal/proxy` builds one reverse proxy per configured origin with a shared connection pool. The `Rewrite` API sets the upstream URL and rebuilds forwarding headers from the inbound connection. The request method, body, escaped path, valid query parameters, and end-to-end headers are forwarded. Go removes hop-by-hop headers and sanitizes malformed query fields. [Go ReverseProxy documentation](https://pkg.go.dev/net/http/httputil#ReverseProxy)
- Each request gets one eligible backend selection. Connection failures return `502`, transport timeouts return `504`, and upstream HTTP error responses pass through. A request already assigned to a backend can still finish after that backend is excluded. The proxy avoids retrying requests with side effects.
- `internal/health` runs one cancellable worker per configured origin with a reusable HTTP client. The first `HEAD /` probe starts immediately. Each worker waits for the configured interval after a probe completes, so probes for a backend never overlap. A 2xx response is a success. Other responses, redirects, connection failures, and timeouts count as failures. Health checks and incoming requests share the pooled transport. Network I/O runs outside the health state lock.
- Backends start ineligible and join after the configured number of consecutive successes. An eligible backend remains in rotation until it reaches the failure threshold. A probe result resets the opposite streak. The monitor records the last probe and eligibility transition times and counts transitions in each direction.
- `GET` and `HEAD /healthz` return `200` while the proxy serves traffic. `GET` and `HEAD /readyz` check whether an actively healthy backend can admit a new request, including a trial after cooldown. Readiness and regular requests return `503` during startup or whenever no backend can admit a request. Readiness checks do not use trial slots.
- `internal/server` supplies the HTTP lifecycle shared by both commands. On proxy shutdown, the signal cancels probes and the HTTP server drains active client requests.

The optional `health` mapping accepts the following settings. You can omit individual fields to keep their defaults.

| Field | Default | Meaning |
| --- | --- | --- |
| `interval` | `5s` | Positive Go duration to wait between probes |
| `timeout` | `2s` | Positive Go duration that bounds a probe |
| `failure_threshold` | `2` | Consecutive failures required to exclude an eligible backend |
| `success_threshold` | `2` | Consecutive successes required for startup eligibility or recovery |

The optional `routing` and `circuit_breaker` sections retain these defaults when omitted.

| Setting | Default | Meaning |
| --- | --- | --- |
| `routing.strategy` | `round_robin` | `round_robin`, `least_connections`, or `ewma` |
| `routing.ewma_alpha` | `0.2` | Fraction of each new latency sample, greater than zero and at most one |
| `routing.load_sensitivity` | `1` | Finite nonnegative weight on the active-request count. Zero uses latency alone |
| `circuit_breaker.failure_threshold` | `3` | Positive integer count of consecutive eligible failures that opens the circuit |
| `circuit_breaker.cooldown` | `10s` | Positive duration before a new trial can be admitted |
| `circuit_breaker.half_open_limit` | `1` | Positive integer cap on concurrent trial requests per backend |
| `circuit_breaker.half_open_successes` | `2` | Positive integer count of successful trials required to close the circuit |

EWMA ranks eligible backends by smoothed response-header latency multiplied by `1 + load_sensitivity × in_flight`. It starts with a 100 ms estimate and gives idle backends an initial sample and a refresh opportunity after ten seconds without an assignment. Successful observations use a 1 ms floor. The estimate measures the time from transport dispatch through response headers, so it does not track how long an upstream takes to stream its body. Active assignments remain counted until forwarding exits.

The circuit breaker counts upstream transport errors, timeouts, response-body read failures, and HTTP 5xx responses. HTTP 4xx and other completed non-5xx responses reset the failure streak. Client cancellations and observed upload read errors release the slot without affecting the streak. Failures are ordered by completion, and completions from an older circuit state cannot alter a newer one. A failed half-open trial restarts cooldown. Recovery waits for outstanding trials so a late failure can veto closing.

Circuit state is local to the proxy process and independent of active probe results. Half-open recovery needs actual request traffic. Round robin includes available trials in rotation. The ranked strategies reserve every fourth selection for a trial when both regular and trial traffic are eligible, so a repeatedly failing trial cannot take all traffic. Each trial has a 30-second upstream context deadline. Regular requests retain the existing dial, TLS handshake, and response-header timeouts and stream their response bodies under the client context. Upgraded streams retain Go's forwarding behavior and only their transport handshake is observed. The proxy makes one backend assignment and does not issue application-level retries.

`Handler.Snapshot()` provides internal diagnostics with strategy, configured origin, probe eligibility, selection counts, last selection time, forwarding duration, upstream response-header duration, in-flight counts, EWMA, and circuit state and transition counts. Ranked selection scans the configured list, and all forwarding and probes run outside routing locks.

## Reproduce the benchmarks

The standalone Go load generator and the six-scenario comparison suite are documented in the [benchmark guide](benchmarks/README.md). The suite writes raw JSON and CSV, exact proxy settings, fault timelines, and a comparative Markdown report.

## Format and test

```powershell
gofmt -w cmd internal
go vet ./...
go test ./...
go test -race ./...
```

On Windows, the race detector requires a supported Go architecture and a compatible C compiler on `PATH` with cgo enabled. With a compatible MinGW-w64 compiler available, run the race suite with the following PowerShell commands. [Go race detector requirements](https://go.dev/doc/articles/race_detector#Requirements)

```powershell
$env:CGO_ENABLED = '1'
go test -race ./...
```
