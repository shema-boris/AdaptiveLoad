# AdaptiveLoad

AdaptiveLoad Phase 1 is a configurable Layer 7 HTTP reverse proxy that sends requests to a fixed list of backends in round-robin order.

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

Open four PowerShell windows in the repository root. Run one line in each window.

```powershell
.\bin\mockserver.exe -listen 127.0.0.1:8081 -id backend-1
.\bin\mockserver.exe -listen 127.0.0.1:8082 -id backend-2 -delay 150ms
.\bin\mockserver.exe -listen 127.0.0.1:8083 -id backend-3
.\bin\proxy.exe -config .\config.yaml
```

In another PowerShell window, send six sequential requests. With a fresh proxy and no other request traffic, the output is `backend-1`, `backend-2`, `backend-3`, then the same sequence again.

```powershell
1..6 | ForEach-Object { curl.exe -sS "http://127.0.0.1:8080/demo?sample=$_" }
curl.exe -i http://127.0.0.1:8080/healthz
```

Stop backend 2 with **Ctrl+C** in its window, then run the next commands. Each turn for backend 2 returns `502`. The other two backends return `200`, and `/healthz` still returns `200`. Stop both remaining backends and call `/healthz` again to see `503`.

```powershell
1..6 | ForEach-Object { curl.exe -sS -w "HTTP %{http_code}\n" http://127.0.0.1:8080/demo }
curl.exe -i http://127.0.0.1:8080/healthz
```

For an upstream HTTP failure instead of a connection failure, restart backend 2 with the following command. Its turns return the backend's own `503` and `X-Backend-ID` header.

```powershell
.\bin\mockserver.exe -listen 127.0.0.1:8082 -id backend-2 -delay 150ms -status 503
```

To shut everything down gracefully, press **Ctrl+C** in the proxy window first and wait for it to exit. Then press **Ctrl+C** in each running mock backend window. Each process stops listening and gives active HTTP requests up to 15 seconds to finish before canceling their contexts and closing connections.

## Configuration and request handling

- `listen` accepts a DNS name or IP with a numeric port from 1 to 65535, or `:port` to bind all interfaces. Enclose IPv6 addresses in brackets.
- `backends` must contain at least one HTTP or HTTPS origin in selection order. An origin may have an explicit port and an optional trailing slash. Credentials, base paths, queries, and fragments are rejected. The loader also rejects unknown fields, duplicate YAML keys, and additional documents.
- `internal/backend` validates origins, `internal/config` loads YAML, and `internal/balancer` advances the round-robin cursor under a mutex. The lock covers selection only, so requests can reach backends concurrently.
- `internal/proxy` builds one reverse proxy per configured origin with a shared connection pool. The `Rewrite` API sets the upstream URL and rebuilds forwarding headers from the inbound connection. The request method, body, escaped path, valid query parameters, and end-to-end headers are forwarded. Go removes hop-by-hop headers and sanitizes malformed query fields. [Go ReverseProxy documentation](https://pkg.go.dev/net/http/httputil#ReverseProxy)
- Each request gets one backend selection. Connection failures return `502`, transport timeouts return `504`, and upstream HTTP error responses pass through. The proxy does not retry on another backend, which avoids replaying requests with side effects and preserves round-robin behavior during failures.
- `GET /healthz` and `HEAD /healthz` probe configured origins in parallel with `HEAD /` and a shared two-second deadline. Any response below `500` indicates an available backend. If every probe fails, the endpoint returns `503`. Probes do not follow redirects or change routing order. This checks current availability at the cost of sending probe traffic on each health request.
- `internal/server` supplies the HTTP lifecycle shared by both commands.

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
