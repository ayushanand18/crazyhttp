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

// Any other verifier (RS256, opaque tokens, an IdP): return claims or an error.
server.Use(crazyserver.JWTAuthFunc(func(ctx context.Context, token string) (map[string]interface{}, error) {
	return verifyWithJWKS(ctx, token)
}))
```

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
