# MCP server

A crazyhttp server can also be a [Model Context Protocol](https://modelcontextprotocol.io) server, so AI clients can call your Go functions as tools, read content as resources and fetch prompt templates. It runs in the same process as your HTTP routes, on its own listener.

## Quickstart

Turn the listener on in `configs/config.yaml`:

```yaml
service:
  mcp:
    enabled: true
    address:
      ip: "127.0.0.1"
      port: 4432
```

Register what you want to expose before calling `ListenAndServe`:

```go
package main

import (
	"context"
	"fmt"
	"log"

	crazyserver "github.com/ayushanand18/crazyhttp/pkg/server"
	"github.com/ayushanand18/crazyhttp/pkg/types"
)

type lookupArgs struct {
	OrderID string `json:"order_id"`
}

var orders = map[string]map[string]string{
	"A-100": {"id": "A-100", "status": "shipped"},
}

func lookupOrder(ctx context.Context, request interface{}) (interface{}, error) {
	args, err := crazyserver.DecodeJsonRequest[lookupArgs](request)
	if err != nil {
		return nil, err
	}
	if args.OrderID == "" {
		return nil, fmt.Errorf("order_id is required")
	}
	order, found := orders[args.OrderID]
	if !found {
		return nil, fmt.Errorf("no order with ID %s", args.OrderID)
	}
	return order, nil
}

func refundPolicy(ctx context.Context, request interface{}) (interface{}, error) {
	return "Refunds are accepted within 30 days.", nil
}

func summariseOrder(ctx context.Context, request interface{}) (interface{}, error) {
	args := request.(map[string]interface{})
	return fmt.Sprintf("Summarise order %v for a support agent.", args["order_id"]), nil
}

func main() {
	ctx := context.Background()

	server := crazyserver.NewHttpServer(ctx)
	if err := server.Initialize(ctx); err != nil {
		log.Fatalf("Server failed to Initialize: %v", err)
	}

	server.WithMCP(types.MCPOptions{Name: "orders", Version: "1.0.0"})

	server.MCPTool(types.MCPTool{
		Name:        "lookup_order",
		Description: "Fetch an order by its ID.",
		InputSchema: lookupArgs{},
	}, lookupOrder)

	server.MCPResource(types.MCPResource{
		URI:      "docs://refund-policy",
		Name:     "Refund policy",
		MimeType: "text/markdown",
	}, refundPolicy)

	server.MCPPrompt(types.MCPPrompt{
		Name:      "summarise_order",
		Arguments: []types.MCPPromptArgument{{Name: "order_id", Required: true}},
	}, summariseOrder)

	if err := server.ListenAndServe(ctx); err != nil {
		log.Fatalf("Server failed to start: %v", err)
	}
}
```

Clients connect to `http://127.0.0.1:4432/mcp`.

## Try it with curl

Call the tool:

```sh
curl http://127.0.0.1:4432/mcp \
  -H 'Content-Type: application/json' \
  -d '{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"lookup_order","arguments":{"order_id":"A-100"}}}'
```

```json
{"jsonrpc":"2.0","id":1,"result":{"content":[{"type":"text","text":"{\"id\":\"A-100\",\"status\":\"shipped\"}"}]}}
```

List the tools a client will see:

```sh
curl http://127.0.0.1:4432/mcp \
  -H 'Content-Type: application/json' \
  -d '{"jsonrpc":"2.0","id":2,"method":"tools/list"}'
```

```json
{"jsonrpc":"2.0","id":2,"result":{"tools":[{"name":"lookup_order","description":"Fetch an order by its ID.","inputSchema":{"properties":{"order_id":{"type":"string"}},"required":["order_id"],"type":"object"}}]}}
```

## Connect a client

Any client that supports the Streamable HTTP transport can connect to the URL. For Claude Code:

```sh
claude mcp add --transport http orders http://127.0.0.1:4432/mcp
```

If the server requires credentials, pass them as a header:

```sh
claude mcp add --transport http orders http://127.0.0.1:4432/mcp \
  --header "Authorization: Bearer <token>"
```

## Tools

A tool is a function the model can call. The handler has the same shape as a route handler and receives the call's arguments as decoded JSON; use `DecodeJsonRequest` to turn them into a struct.

`InputSchema` takes a sample value, and its Go type becomes the JSON Schema the client sees. A field is required unless it is a pointer or tagged `omitempty`. To write the schema by hand, for example to add field descriptions or enums, pass a `json.RawMessage`:

```go
InputSchema: json.RawMessage(`{
	"type": "object",
	"properties": {"order_id": {"type": "string", "description": "For example A-100"}},
	"required": ["order_id"]
}`),
```

!!! warning "Validate arguments in the handler"
    The schema is only advertised to the client; calls are not checked against it. A missing field reaches you as its zero value after decoding, and a call without `arguments` passes a `nil` request.

| Handler returns | The model gets |
| --- | --- |
| `string` or `[]byte` | The value as text |
| Anything else | The value encoded as JSON text |
| An error | The error message, marked as a failed call (`isError: true`) |

Results are always text; image and audio content is not supported.

## Resources

A resource is content a client reads by URI. The handler receives the URI and returns a `string` for text or a `[]byte` for binary, which is sent base64-encoded. Each URI is registered individually; URI templates are not supported.

## Prompts

A prompt is a reusable template. The handler receives the arguments as `map[string]interface{}`, and a call that leaves out an argument marked `Required` is rejected before the handler runs. Return a `string` for a single user message, or a list for a longer exchange:

```go
return []types.MCPPromptMessage{
	{Role: "user", Text: "Summarise order A-100."},
	{Role: "assistant", Text: "Which details matter most?"},
}, nil
```

## Authentication

Server-wide middleware registered with `Use` or `WithSecurity` runs on every MCP request, so the auth on your API also covers MCP:

```go
server.Use(crazyserver.APIKeyAuth("X-API-Key", keys))
```

A rejected request gets the plain HTTP status, such as `401`, with an empty body. The server does not implement MCP's OAuth discovery, so configure the credential in the client as a header. The available auth middleware is listed in [Middleware & options](middleware-and-options.md).

Other middleware and options do not reach MCP: per-route settings, handler and read/write timeouts, `UseResponse`, and the metrics, traces and access logs from `WithObservability`. Set a deadline inside any handler that calls a slow dependency.

## Security

- The listener binds to `127.0.0.1` by default and speaks plain HTTP. Put a proxy with TLS and authentication in front of it before exposing it on another interface.
- Requests with a browser `Origin` header are refused with `403` unless the origin is on localhost or listed in `MCPOptions.AllowedOrigins`. This stops a web page from driving a local server through the user's browser. Listing `*` turns the protection off.
- Error messages from your handlers are sent to the client as they are, so keep internal details out of them.

## Protocol support

| Method | Purpose |
| --- | --- |
| `initialize`, `ping` | Handshake and liveness |
| `tools/list`, `tools/call` | List and call tools |
| `resources/list`, `resources/read` | List and read resources |
| `prompts/list`, `prompts/get` | List and render prompts |

The server speaks protocol versions `2025-06-18`, `2025-03-26` and `2024-11-05`. It advertises only the features that have something registered.

Each `POST /mcp` carries one JSON-RPC message of up to 4 MiB and gets one JSON response. The server is stateless, which rules out sessions, SSE streams (`GET /mcp` returns `405`), and server-initiated messages such as progress, sampling and list-changed notifications. JSON-RPC batches, pagination and the stdio transport are not supported either.

| Error code | Cause |
| --- | --- |
| `-32700` | The body is not a single JSON-RPC message |
| `-32600` | Not a JSON-RPC 2.0 call |
| `-32601` | Unknown method, or nothing registered for that feature |
| `-32602` | Unknown tool, resource or prompt, or invalid parameters |
| `-32603` | A resource or prompt handler failed, or any handler panicked |

These errors arrive with HTTP status `200`; the error is in the body.
