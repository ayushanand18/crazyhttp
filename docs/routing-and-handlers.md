# Routing & handlers

## Registering routes

Every HTTP verb has a matching method on the server. Each call returns a route builder; finish the chain with `Serve`.

```go
server.GET("/test").Serve(handler)
server.POST("/test").Serve(handler)
server.PUT("/test").Serve(handler)
server.PATCH("/test").Serve(handler)
server.DELETE("/test").Serve(handler)
server.HEAD("/test").Serve(handler)
server.OPTIONS("/test").Serve(handler)
```

A handler always has the same shape (`pkg/types.HandlerFunc`):

```go
func(ctx context.Context, request interface{}) (response interface{}, err error)
```

By default the request body is JSON-decoded into `request` and the returned value is JSON-encoded. Return a `string` or `[]byte` to send it verbatim.

## Path and query values

Patterns use gorilla/mux syntax. A slug such as `{user_id}` is captured, and single-valued query parameters are collected for you. Both arrive on the handler context:

```go
server.GET("/users/{user_id}").Serve(func(ctx context.Context, request interface{}) (interface{}, error) {
	pathValues := ctx.Value(constants.HttpRequestPathValues).(map[string]string)
	query := ctx.Value(constants.HttpRequestURLParams).(map[string]string)
	_ = ctx.Value(constants.HttpRequestHeaders) // http.Header
	return pathValues["user_id"], nil
})
```

Use the keys in `pkg/constants`: `HttpRequestPathValues`, `HttpRequestURLParams`, `HttpRequestHeaders`.

## Typed payloads

Decode the generic request into a struct with the generic helper, the same way the `slug_matching` example does:

```go
type MyCustomRequestType struct {
	UserName string `json:"user_name"`
}

req, err := crazyserver.DecodeJsonRequest[MyCustomRequestType](request)
```

## Custom decoding and encoding

`WithDecoder` and `WithEncoder` replace the default JSON behaviour per route:

```go
server.GET("/users/{user_id}").
	WithDecoder(myDecoder). // types.HttpDecoder
	WithEncoder(myEncoder). // types.HttpEncoder
	Serve(handler)
```

A decoder receives the raw `*http.Request` and returns the value handed to the handler. An encoder receives the handler's return value and produces response headers plus body bytes.

Without a decoder the body is parsed as JSON. An empty body gives the handler a `nil` request, and a body that is not valid JSON is answered with `400` before the handler runs.

## Errors

Return a typed error from `pkg/errors` and the library maps it to a status code. Attach `WithErrorEncoder` when error responses need a custom shape:

```go
return nil, errors.InternalServerError.New("Could not read audio file.")
```

## MCP server

The same process can serve tools, resources and prompts to AI clients over the [Model Context Protocol](https://modelcontextprotocol.io). Register them on the server and enable the listener with `service.mcp.enabled: true`; clients connect to `POST http://127.0.0.1:4432/mcp`.

```go
server.WithMCP(types.MCPOptions{Name: "orders", Version: "1.0.0"})

type lookupArgs struct {
	OrderID string `json:"order_id"`
}

server.MCPTool(types.MCPTool{
	Name:        "lookup_order",
	Description: "Fetch an order by its ID.",
	InputSchema: lookupArgs{},
}, func(ctx context.Context, request interface{}) (interface{}, error) {
	args, err := crazyserver.DecodeJsonRequest[lookupArgs](request)
	if err != nil {
		return nil, err
	}
	return findOrder(ctx, args.OrderID)
})

server.MCPResource(types.MCPResource{URI: "docs://refund-policy", Name: "Refund policy", MimeType: "text/markdown"},
	func(ctx context.Context, request interface{}) (interface{}, error) { return refundPolicy, nil })

server.MCPPrompt(types.MCPPrompt{
	Name:      "summarise_order",
	Arguments: []types.MCPPromptArgument{{Name: "order_id", Required: true}},
}, func(ctx context.Context, request interface{}) (interface{}, error) {
	args := request.(map[string]interface{})
	return "Summarise order " + args["order_id"].(string), nil
})
```

A tool handler gets the call's arguments as decoded JSON. A string or `[]byte` result reaches the model as text, anything else as JSON, and an error as a failed tool call the model can read. Resource handlers return a string (text) or `[]byte` (binary); prompt handlers return a string or a `[]types.MCPPromptMessage`.

What to know before relying on it:

- The transport is Streamable HTTP in its simplest form: one JSON-RPC request, one JSON response. There are no sessions and no server-to-client stream, so server-initiated notifications, sampling and progress updates are not available. The stdio transport is not implemented.
- Server-wide `Use` middleware guards the endpoint, so the auth you configured for the API also applies to MCP.
- Requests carrying a browser `Origin` are refused unless the origin is on localhost or listed in `MCPOptions.AllowedOrigins`.
