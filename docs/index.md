# crazyhttp

A modern HTTP server library written in pure Go for faster prototyping — an HTTP/3-native alternative to FastAPI.

One server value speaks **HTTP/1.1, HTTP/2 and HTTP/3 (+TLS)** at the same time. Routes are declared with a short fluent chain, and handlers stay plain Go functions.

## Minimal server

```go
package main

import (
	"context"
	"log"

	crazyserver "github.com/ayushanand18/crazyhttp/pkg/server"
)

func main() {
	ctx := context.Background()

	server := crazyserver.NewHttpServer(ctx)
	if err := server.Initialize(ctx); err != nil {
		log.Fatalf("Server failed to Initialize: %v", err)
	}

	server.GET("/test").Serve(func(ctx context.Context, request interface{}) (interface{}, error) {
		return "Hello World from GET.", nil
	})

	if err := server.ListenAndServe(ctx); err != nil {
		log.Fatalf("Server failed to start: %v", err)
	}
}
```

## What you get

| Area | Support |
| --- | --- |
| Protocols | HTTP/1.1, HTTP/1.1 over TLS, HTTP/3 (QUIC) with `Alt-Svc` advertisement |
| Routing | Gorilla mux patterns, including slugs such as `/users/{user_id}` |
| Payloads | JSON by default; custom decoder/encoder per route |
| Middleware | Per-route before/after middleware, custom error encoder |
| Streaming | Server-sent streaming responses for LLM/media workloads |
| Realtime | WebSocket endpoints with channel-based handlers |
| AI clients | MCP server exposing tools, resources and prompts — see [MCP server](mcp.md) |
| Docs | Automatic OpenAPI 3.0.3 + Swagger UI from route metadata — see [OpenAPI / Swagger docs](openapi-docs.md) |
| Config | Single `configs/config.yaml` for ports, TLS and protocol toggles |
| Errors | Typed errors in `pkg/errors` mapped to HTTP status codes |

## Next steps

1. [Getting started](getting-started.md) — install the module, write `config.yaml`, run an example.
2. [Routing & handlers](routing-and-handlers.md) — verbs, path/query values, typed payloads.
3. [OpenAPI / Swagger docs](openapi-docs.md) — turn on `/docs` and `/openapi.json` in one call.
4. [MCP server](mcp.md) — expose Go functions to AI clients.

Before running an HTTP/3 server, increase the UDP receive buffer as described in the [quic-go wiki](https://github.com/quic-go/quic-go/wiki/UDP-Buffer-Sizes).
