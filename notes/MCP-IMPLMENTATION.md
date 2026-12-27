## MCP Implementation and Architecture

User guide: [docs/mcp.md](/docs/mcp.md). Code: `pkg/server/mcp.go`.

1. tools
2. resources
3. prompts

code
```golang
server.WithMCP(types.MCPOptions{Name: "orders", Version: "1.0.0"})

server.MCPTool(types.MCPTool{Name: "lookup_order", InputSchema: lookupArgs{}}, toolHandler)
server.MCPResource(types.MCPResource{URI: "docs://refund-policy", Name: "Refund policy"}, resourceHandler)
server.MCPPrompt(types.MCPPrompt{Name: "summarise_order"}, promptHandler)
```

* request flow: `POST /mcp` on its own listener (`service.mcp.*`) -> origin check -> server-wide `Use` middleware -> JSON-RPC dispatch -> handler
* stateless: one JSON-RPC message in, one JSON response out; no sessions or SSE stream

* methods served
method              | description
--------------------|--------------------------
initialize          | negotiate version, advertise registered features
ping                | liveness
tools/list          | list all tools
tools/call          | run a tool
resources/list      | list all resources
resources/read      | read a resource by URI
prompts/list        | list all prompts
prompts/get         | render a prompt
