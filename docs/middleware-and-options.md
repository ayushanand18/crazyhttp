# Middleware & options

## Server-wide middleware

`Use` registers request middleware for every route; it runs before any per-route middleware, in registration order. `UseResponse` is the matching hook on the way out:

```go
server.Use(requestLogger)                       // every route
server.Use(crazyserver.JWTAuth(secret))         // every route, after the logger
server.GET("/test").WithBeforeServe(routeOnly).Serve(handler)
```

Any middleware error stops the request and is mapped to a status code from `pkg/errors` (auth failures become `401`, rate limiting `429`, and so on).

## Per-route middleware

```go
server.GET("/test").
	WithBeforeServe(addRequestID). // types.HttpRequestMiddleware: (ctx, request) -> (ctx, request, err)
	WithAfterServe(addTiming).     // types.HttpResponseMiddleware: (ctx, response) -> (response, err)
	Serve(handler)
```

## Authentication

Auth ships as ordinary middleware, so it works per-route with `WithBeforeServe` or globally with `Use`. On success the identity lands in the handler context (`constants.AuthenticatedUser`, plus `constants.AuthClaims` for JWT):

```go
// Fixed user list — good for tools and tests.
server.GET("/admin").WithBeforeServe(crazyserver.BasicAuth(map[string]string{"ada": "lovelace"})).Serve(handler)

// Your own credential store.
server.Use(crazyserver.BasicAuthFunc(func(user, pass string) bool { return lookupUser(user, pass) }))

// HS256 bearer tokens.
server.Use(crazyserver.JWTAuth([]byte(os.Getenv("JWT_SECRET"))))

// OAuth 2.0 / OIDC access tokens (RS256, ES256), verified against the
// provider's published keys. Issuer and audience are checked when set.
server.Use(crazyserver.OAuthJWKS(types.OAuthOptions{
	JWKSURL:  "https://idp.example.com/.well-known/jwks.json",
	Issuer:   "https://idp.example.com",
	Audience: "orders-api",
}))

// Any other verifier (opaque tokens, other algorithms): return claims or an error.
server.Use(crazyserver.JWTAuthFunc(func(ctx context.Context, token string) (map[string]interface{}, error) {
	return introspect(ctx, token)
}))

// API keys in a header: a fixed key -> identity map, or your own lookup.
server.Use(crazyserver.APIKeyAuth("X-API-Key", map[string]string{"k-123": "billing-service"}))
server.Use(crazyserver.APIKeyAuthFunc("X-API-Key", func(ctx context.Context, key string) (string, bool) {
	return lookupKey(ctx, key)
}))
```

`OAuthJWKS` fetches the key set on first use and caches it for `RefreshIntervalSeconds` (an hour by default). A token signed with a key that is not in the cache triggers a re-fetch, at most once a minute, so key rotation is picked up without a restart. No background goroutine is involved; the fetch happens on the request that needs it.

### Roles

`RequireRoles` runs after an auth middleware and allows the request when the caller holds at least one of the listed roles. An unauthenticated request gets `401`, a caller without the role `403`:

```go
server.DELETE("/orders/{id}").
	WithBeforeServe(crazyserver.RequireRoles("admin", "orders:write")).
	Serve(handler)
```

Roles are read from the token's `roles` claim or its space-separated `scope` claim. For API keys, Basic auth or any other source, store a `[]string` under `constants.AuthRoles` in a middleware of your own and it is used instead.

Server-wide `Use` middleware also guards streaming routes and WebSocket upgrades.

## Request validation

Give the route an input schema, struct tags, and `ValidateRequest`. Bad payloads are answered with `422` and a `{"error":"validation_failed","fields":{...}}` body before the handler runs:

```go
type CreateUser struct {
	Name  string `json:"name" validate:"required,min=2"`
	Email string `json:"email" validate:"required,email"`
	Age   int    `json:"age" validate:"min=18,max=120"`
}

server.POST("/users").
	WithInputSchema(CreateUser{}).
	WithOptions(types.MethodOptions{ValidateRequest: true}).
	Serve(handler)
```

Supported rules: `required`, `min=N`, `max=N` (string/slice length or numeric value), `email`, `omitempty`.

## CORS

No CORS headers are sent until you configure a policy. Preflight (`OPTIONS` with `Origin` + `Access-Control-Request-Method`) is answered directly with `204`:

```go
server.WithCORS(types.CORSOptions{
	AllowedOrigins:   []string{"https://app.example.com"},
	AllowedMethods:   []string{"GET", "POST"},
	AllowedHeaders:   []string{"Content-Type", "Authorization"},
	AllowCredentials: true,
	MaxAgeSeconds:    86400,
})
```

A route's own `MethodOptions.AllowedOrigins` still wins for that route's origin check (`403` when disallowed).

## CSRF

Double-submit-cookie protection: safe methods receive a `csrf_token` cookie; unsafe methods must echo it in `X-CSRF-Token`:

```go
server.WithCSRF(types.CSRFOptions{}) // names above are the defaults; Secure marks the cookie HTTPS-only
```

Mismatches are answered with `403` before decoding.

## Route options and rate limiting

```go
server.GET("/streaming").Serve(handler).WithOptions(types.MethodOptions{
	IsStreamingResponse: true, // hand the request to the streaming handler
	AllowedOrigins:      []string{"https://app.example.com", "*.example.com"},
})
```

Rate limiting is a token bucket **per client key** (the `RateLimitOptions.ContextKey` context value, falling back to client IP). Over-limit requests get `429`:

```go
server.GET("/test").Serve(handler).WithRateLimit(types.RateLimitOptions{
	Limit: 100, BucketDurationInSeconds: 60, ContextKey: "rate_limit_custom_key",
})
```

WebSocket endpoints use the same option; over-limit messages are dropped and the socket stays open.

## Request IDs, health, shutdown

- Every request gets an ID: the client's `X-Request-ID` when present, otherwise a generated one. Handlers and custom loggers read `ctx.Value(constants.RequestID)`; the response echoes `X-Request-ID`.
- `GET /health` returns `{"status":"ok"}` by default. Your own `/health` route wins; `server.DisableHealth()` removes it.
- `ListenAndServe` shuts down gracefully when its context is cancelled (5s drain), and `server.Shutdown(ctx)` does the same on demand.

## Observability

Metrics, tracing and access logs are off until asked for, and a route that is not observed runs exactly as before:

```go
server.WithObservability(types.ObservabilityOptions{
	Metrics:   true, // per-route counters and latency histogram
	Tracing:   true, // one OpenTelemetry server span per request
	AccessLog: true, // one structured slog line per request
})
```

- **Metrics** are kept in fixed-size atomic counters per route, so recording a request does not lock or allocate. They are served in Prometheus text format at `/metrics` on the admin listener as `crazyhttp_requests_total{method,route,code}`, `crazyhttp_request_duration_seconds` (histogram) and `crazyhttp_requests_in_flight`.
- **Tracing** uses the OpenTelemetry API with the global tracer provider and propagator. The library does not ship an SDK or exporter: install one in your `main` and spans named `<METHOD> <route>` are exported, continuing the caller's trace from the `traceparent` header. Without an SDK the calls are no-ops. The span is in the handler's context, so child spans attach to it.
- **Access logs** go through `log/slog` at `INFO` with `method`, `route`, `path`, `status`, `duration`, `bytes`, `request_id` and `remote`. Their format is whatever your slog handler produces; install `slog.NewJSONHandler` for JSON.

WebSocket routes are not instrumented.

### Dependency health checks

`GET /health` answers a bare `200` by default. Register checks and it runs them on every call, answering `503` when one fails:

```go
server.AddHealthCheck("postgres", func(ctx context.Context) error { return db.PingContext(ctx) })
```

```json
{"status":"unavailable","checks":{"postgres":"failed"}}
```

The check's error is logged, not returned, since `/health` is public. Checks run one after another on the request's context, so each should respect `ctx` and set its own timeout.

### Admin listener

With `service.admin.enabled: true` a separate listener (default `127.0.0.1:9090`) serves what should not be public:

| Endpoint | Purpose |
| --- | --- |
| `GET /metrics` | Prometheus scrape target |
| `GET /debug/pprof/{heap,goroutine,allocs,block,mutex,threadcreate}` | Runtime profiles for `go tool pprof` (`?debug=1` for text) |
| `GET /debug/pprof/profile?seconds=30` | CPU profile |
| `GET /debug/pprof/trace?seconds=1` | Execution trace |
| `GET` / `PUT /debug/loglevel?level=debug` | Read or change the log level without a restart |

The log-level endpoint changes `ObservabilityOptions.LogLevel` when you pass the `*slog.LevelVar` your handler was built with. When it is nil, it changes the level of slog's built-in default handler, which has no effect once you call `slog.SetDefault` with a handler of your own.
