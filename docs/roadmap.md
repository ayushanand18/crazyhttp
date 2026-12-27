# Roadmap

The library already covers simultaneous H/1.1 + H/3 serving, slug routing, JSON and media responses, SSE streaming, WebSockets, per-route middleware, custom encoders/decoders, typed errors, automatic OpenAPI docs, observability and an MCP server.

The list below is ordered by how often the gap shows up when porting a FastAPI, Fiber, Echo or Gin service. Each item is meant to land in the existing idiom (a `types.*Options` struct plus a fluent `With…` method), not as a parallel API.

## Done

- **Server-wide middleware** — `Use(...)` / `UseResponse(...)` on the server, running before/after the per-route hooks.
- **Rate limiter correctness** — one token bucket per key, and handlers answer `429` when `Allow` fails (WebSocket messages are dropped instead).
- **Request validation** — `validate` tags on the input schema plus `MethodOptions{ValidateRequest: true}` produce a `422` with per-field errors before the handler runs.
- **Auth middleware** — `BasicAuth`/`BasicAuthFunc` and HS256 `JWTAuth`/`JWTAuthFunc` as ordinary middleware, composable per-route or server-wide.
- **Real CORS / CSRF** — opt-in `WithCORS` (with preflight handling) and double-submit-cookie `WithCSRF`; nothing is sent when unconfigured.
- **Graceful shutdown** — context cancellation drains listeners; `Shutdown(ctx)` is public.
- **Request IDs and health** — `constants.RequestID` in every handler context with an echoed `X-Request-ID` header, and `GET /health` by default.
- **Server timeouts** — `service.http.read_timeout_seconds` / `write_timeout_seconds` on the TCP listeners, alongside graceful shutdown.
- **Auth in OpenAPI** — `WithSecurity` on a route or the server enforces an auth middleware and emits its `securitySchemes`.
- **More auth** — API keys, OAuth 2.0 tokens verified against a JWKS endpoint, and role checks with `RequireRoles`.
- **Observability** — Prometheus metrics, OpenTelemetry tracing, structured access logs, dependency health checks, and an admin listener with pprof and a log-level switch.
- **MCP server** — tools, resources and prompts over Streamable HTTP.
- **Endpoint timeouts** — per-endpoint handler deadlines that answer `504` at the deadline.

## Next

1. **Route groups** — a shared prefix + middleware bundle for a set of routes, instead of repeating prefixes per route.
2. **Static files and uploads** — a file-server route helper and multipart/form parsing helpers for handlers.

Progress is tracked in `notes/TODO.md` in the repository.
