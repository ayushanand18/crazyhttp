# Roadmap

The library already covers simultaneous H/1.1 + H/3 serving, slug routing, JSON and media responses, SSE streaming, WebSockets, per-route middleware, custom encoders/decoders, typed errors and — now — automatic OpenAPI docs.

The list below is ordered by how often the gap shows up when porting a FastAPI, Fiber, Echo or Gin service. Each item is meant to land in the existing idiom (a `types.*Options` struct plus a fluent `With…` method), not as a parallel API.

## Done

- **Server-wide middleware** — `Use(...)` / `UseResponse(...)` on the server, running before/after the per-route hooks.
- **Rate limiter correctness** — one token bucket per key, and handlers answer `429` when `Allow` fails (WebSocket messages are dropped instead).
- **Request validation** — `validate` tags on the input schema plus `MethodOptions{ValidateRequest: true}` produce a `422` with per-field errors before the handler runs.
- **Auth middleware** — `BasicAuth`/`BasicAuthFunc` and HS256 `JWTAuth`/`JWTAuthFunc` as ordinary middleware, composable per-route or server-wide.
- **Real CORS / CSRF** — opt-in `WithCORS` (with preflight handling) and double-submit-cookie `WithCSRF`; nothing is sent when unconfigured.
- **Graceful shutdown** — context cancellation drains listeners; `Shutdown(ctx)` is public.
- **Request IDs and health** — `constants.RequestID` in every handler context with an echoed `X-Request-ID` header, and `GET /health` by default.
- **Auth in OpenAPI** — emit `securitySchemes` for routes guarded by the built-in auth middleware.
- **Server timeouts** — per-server read/write timeouts alongside graceful shutdown.

## Next

1. **Route groups** — a shared prefix + middleware bundle for a set of routes, instead of repeating prefixes per route.
2. **Observability** — a structured access-log middleware built on the request ID, and a `/metrics` endpoint in Prometheus format.
3. **Static files and uploads** — a file-server route helper and multipart/form parsing helpers for handlers.

Progress is tracked in `notes/TODO.md` in the repository.
