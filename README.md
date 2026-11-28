# AdaptiveLoad

AdaptiveLoad is a configurable Layer 7 HTTP reverse proxy. Phase 2 adds active health checks and routes requests in round-robin order across healthy backends.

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

Use `-health-delay 1s` with the sample configuration to trigger probe timeouts. Use `-health-status 200 -status 503` to keep a mock eligible while making its regular responses fail. Stop all backends and wait seven seconds to see `/readyz` and `/demo` return `503` while `/healthz` returns `200`.

To shut everything down gracefully, press **Ctrl+C** in the proxy window first and wait for it to exit. Then press **Ctrl+C** in each running mock backend window. Each process stops listening and gives active HTTP requests up to 15 seconds to finish before canceling their contexts and closing connections.

## Configuration and request handling

- `listen` accepts a DNS name or IP with a numeric port from 1 to 65535, or `:port` to bind all interfaces. Enclose IPv6 addresses in brackets.
- `backends` must contain at least one HTTP or HTTPS origin in selection order. An origin may have an explicit port and an optional trailing slash. Credentials, base paths, queries, and fragments are rejected. The loader also rejects unknown fields, duplicate YAML keys, and additional documents.
- `internal/backend` validates origins, `internal/config` loads YAML, and `internal/balancer` advances the round-robin cursor under a mutex. The lock covers selection only, so requests can reach backends concurrently.
- `internal/proxy` builds one reverse proxy per configured origin with a shared connection pool. The `Rewrite` API sets the upstream URL and rebuilds forwarding headers from the inbound connection. The request method, body, escaped path, valid query parameters, and end-to-end headers are forwarded. Go removes hop-by-hop headers and sanitizes malformed query fields. [Go ReverseProxy documentation](https://pkg.go.dev/net/http/httputil#ReverseProxy)
- Each request gets one eligible backend selection. Connection failures return `502`, transport timeouts return `504`, and upstream HTTP error responses pass through. A request already assigned to a backend can still finish after that backend is excluded. The proxy avoids retrying requests with side effects.
- `internal/health` runs one cancellable worker per configured origin with a reusable HTTP client. The first `HEAD /` probe starts immediately. Each worker waits for the configured interval after a probe completes, so probes for a backend never overlap. A 2xx response is a success. Other responses, redirects, connection failures, and timeouts count as failures. Health checks and incoming requests share the pooled transport. Network I/O runs outside the health state lock.
- Backends start ineligible and join after the configured number of consecutive successes. An eligible backend remains in rotation until it reaches the failure threshold. A probe result resets the opposite streak. The monitor records the last probe and eligibility transition times and counts transitions in each direction.
- `GET` and `HEAD /healthz` return `200` while the proxy serves traffic. `GET` and `HEAD /readyz` report cached backend availability. Readiness and regular requests return `503` during startup or whenever no backend is eligible.
- `internal/server` supplies the HTTP lifecycle shared by both commands. On proxy shutdown, the signal cancels probes and the HTTP server drains active client requests.

The optional `health` mapping accepts the following settings. You can omit individual fields to keep their defaults.

| Field | Default | Meaning |
| --- | --- | --- |
| `interval` | `5s` | Positive Go duration to wait between probes |
| `timeout` | `2s` | Positive Go duration that bounds a probe |
| `failure_threshold` | `2` | Consecutive failures required to exclude an eligible backend |
| `success_threshold` | `2` | Consecutive successes required for startup eligibility or recovery |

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
