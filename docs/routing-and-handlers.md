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

Handlers of the same shape can be exposed to AI clients as tools, resources and prompts. See [MCP server](mcp.md).
