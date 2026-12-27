# Streaming & WebSockets

## Streaming responses

Mark a route as streaming and push chunks onto the channel the library places in the handler context. The response is served as `text/event-stream`:

```go
func HelloWorldStreaming(ctx context.Context, request interface{}) (interface{}, error) {
	channel := ctx.Value(constants.StreamingResponseChannelContextKey).(chan types.StreamChunk)
	for i := range 5 {
		channel <- types.StreamChunk{Id: uint32(i), Data: []byte(fmt.Sprintf("Chunk: %d \n\n", i))}
	}
	return nil, nil
}

server.GET("/streaming").Serve(HelloWorldStreaming).
	WithOptions(types.MethodOptions{IsStreamingResponse: true})
```

Each chunk still passes through the route encoder, so a custom `WithEncoder` controls the wire format of every event. See `examples/streaming_response/`.

## WebSockets

A WebSocket handler talks over two channels taken from the context — one for inbound messages, one for outbound:

```go
server.WebSocket("/ws-test").
	WithOptions(types.WebSocketOption{AllowedOrigins: []string{"*"}}).
	Serve(func(ctx context.Context) error {
		reqChannel := ctx.Value(constants.WebsocketRequestChannel).(chan types.WebsocketStreamChunk)
		respChannel := ctx.Value(constants.WebsocketResponseChannel).(chan types.WebsocketStreamChunk)

		for chunk := range reqChannel {
			respChannel <- types.WebsocketStreamChunk{
				Data: []byte(fmt.Sprintf("Echo: %s", string(chunk.Data))),
			}
		}
		return nil
	})
```

`types.WebsocketStreamChunk` carries a message type (`WebsocketTextMessage`, `WebsocketBinaryMessage`, close/ping/pong) alongside the payload. WebSocket routes accept the same encoder, rate-limit and origin options as HTTP routes. See `examples/websocket/`.

The upgrade request is guarded like any other request: `HandleHandshake(func(ctx, r) (ctx, error))` runs first, then every server-wide `Use` middleware, and an error from either rejects the upgrade with that error's status (for example `401` from the auth middleware). `WithBeforeServe` runs on each received message and may replace its bytes; an error closes the connection. `WithAfterServe` runs on each outgoing message; an error drops that message.
