package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/url"

	ashttp "github.com/ayushanand18/crazyhttp/internal/http"
	"github.com/ayushanand18/crazyhttp/pkg/errors"
	"github.com/ayushanand18/crazyhttp/pkg/types"
)

// This file implements a Model Context Protocol server over the Streamable
// HTTP transport: a client POSTs one JSON-RPC message to /mcp and gets one
// JSON response. The server is stateless. It keeps no sessions and opens no
// server-to-client stream, so it offers tools, resources and prompts but
// cannot send notifications of its own.

// mcpProtocolVersions lists the protocol revisions this server speaks,
// newest first. A client asking for any other gets the newest.
var mcpProtocolVersions = [...]string{"2025-06-18", "2025-03-26", "2024-11-05"}

const mcpMaxRequestBytes = 4 << 20

// JSON-RPC 2.0 error codes.
const (
	rpcParseError     = -32700
	rpcInvalidRequest = -32600
	rpcMethodNotFound = -32601
	rpcInvalidParams  = -32602
	rpcInternalError  = -32603
)

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  interface{}     `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// mcpTool is a registered tool in the shape tools/list returns, plus the
// handler tools/call runs.
type mcpTool struct {
	Name        string                 `json:"name"`
	Description string                 `json:"description,omitempty"`
	InputSchema map[string]interface{} `json:"inputSchema"`
	handler     types.HandlerFunc
}

type mcpResource struct {
	types.MCPResource
	handler types.HandlerFunc
}

type mcpPrompt struct {
	types.MCPPrompt
	handler types.HandlerFunc
}

type mcpContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// WithMCP sets how the server identifies itself to MCP clients and which
// browser origins may call it. The MCP listener itself is switched on with
// service.mcp.enabled.
func (s *server) WithMCP(opts types.MCPOptions) HttpServer {
	s.mcp = opts
	return s
}

// MCPTool registers a tool. The handler receives the call's arguments as
// the decoded JSON object (use DecodeJsonRequest to get a struct). A string
// or []byte result is returned to the model as text, anything else as JSON.
// An error is reported to the model as a failed tool call.
func (s *server) MCPTool(tool types.MCPTool, handler types.HandlerFunc) HttpServer {
	schema := map[string]interface{}{"type": "object"}
	if tool.InputSchema != nil {
		schema = schemaFromValue(tool.InputSchema)
	}
	s.mcpTools = append(s.mcpTools, mcpTool{
		Name:        tool.Name,
		Description: tool.Description,
		InputSchema: schema,
		handler:     handler,
	})
	return s
}

// MCPResource registers a resource. The handler receives the resource URI
// and returns its content: a string as text, a []byte as binary.
func (s *server) MCPResource(resource types.MCPResource, handler types.HandlerFunc) HttpServer {
	s.mcpResources = append(s.mcpResources, mcpResource{MCPResource: resource, handler: handler})
	return s
}

// MCPPrompt registers a prompt template. The handler receives the prompt
// arguments as a map[string]interface{} and returns either a string, which
// becomes a single user message, or a []types.MCPPromptMessage.
func (s *server) MCPPrompt(prompt types.MCPPrompt, handler types.HandlerFunc) HttpServer {
	s.mcpPrompts = append(s.mcpPrompts, mcpPrompt{MCPPrompt: prompt, handler: handler})
	return s
}

func (s *server) mcpHandler() http.Handler {
	mcp := http.NewServeMux()
	mcp.HandleFunc("POST /mcp", s.handleMCP)
	return mcp
}

// handleMCP answers one JSON-RPC message. Server-wide Use middleware guards
// it like any route, so auth configured for the API also covers MCP.
func (s *server) handleMCP(w http.ResponseWriter, r *http.Request) {
	if !s.mcpOriginAllowed(r.Header.Get("Origin")) {
		w.WriteHeader(http.StatusForbidden)
		return
	}

	ctx, err := defaultMiddleware(r.Context(), r)
	for i := 0; err == nil && i < len(s.useMiddlewares); i++ {
		ctx, _, err = s.useMiddlewares[i](ctx, nil)
	}
	if err != nil {
		w.WriteHeader(errors.DecodeErrorToHttpErrorStatus(err))
		return
	}

	var req rpcRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, mcpMaxRequestBytes)).Decode(&req); err != nil {
		writeRPCResponse(w, nil, nil, &rpcError{Code: rpcParseError, Message: "request is not a JSON-RPC message"})
		return
	}
	if req.JSONRPC != "2.0" || req.Method == "" {
		writeRPCResponse(w, req.ID, nil, &rpcError{Code: rpcInvalidRequest, Message: "request is not a JSON-RPC 2.0 call"})
		return
	}
	// A message without an id is a notification and gets no reply.
	if len(req.ID) == 0 {
		w.WriteHeader(http.StatusAccepted)
		return
	}

	result, rpcErr := s.dispatchMCP(ctx, req.Method, req.Params)
	writeRPCResponse(w, req.ID, result, rpcErr)
}

// mcpOriginAllowed guards against a web page driving a local MCP server
// through the user's browser (DNS rebinding). Requests without an Origin
// do not come from a page and pass.
func (s *server) mcpOriginAllowed(origin string) bool {
	if origin == "" || ashttp.IsOriginAllowed(origin, s.mcp.AllowedOrigins) {
		return true
	}
	parsed, err := url.Parse(origin)
	if err != nil {
		return false
	}
	switch parsed.Hostname() {
	case "localhost", "127.0.0.1", "::1":
		return true
	}
	return false
}

func writeRPCResponse(w http.ResponseWriter, id json.RawMessage, result interface{}, rpcErr *rpcError) {
	if id == nil {
		id = json.RawMessage("null")
	}
	body, err := json.Marshal(rpcResponse{JSONRPC: "2.0", ID: id, Result: result, Error: rpcErr})
	if err != nil {
		body, _ = json.Marshal(rpcResponse{JSONRPC: "2.0", ID: id, Error: &rpcError{Code: rpcInternalError, Message: "result could not be encoded"}})
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(body)
}

func (s *server) dispatchMCP(ctx context.Context, method string, params json.RawMessage) (result interface{}, rpcErr *rpcError) {
	defer func() {
		if rec := recover(); rec != nil {
			slog.ErrorContext(ctx, "panic recovered in MCP handler", "method", method, "panic:=", rec)
			result, rpcErr = nil, &rpcError{Code: rpcInternalError, Message: "internal error"}
		}
	}()

	// A feature with nothing registered is not advertised by initialize, so
	// its methods fall through to "method not found".
	switch {
	case method == "initialize":
		return s.mcpInitialize(params), nil
	case method == "ping":
		return struct{}{}, nil
	case method == "tools/list" && len(s.mcpTools) > 0:
		return map[string]interface{}{"tools": s.mcpTools}, nil
	case method == "tools/call" && len(s.mcpTools) > 0:
		return s.mcpCallTool(ctx, params)
	case method == "resources/list" && len(s.mcpResources) > 0:
		return map[string]interface{}{"resources": s.mcpResources}, nil
	case method == "resources/read" && len(s.mcpResources) > 0:
		return s.mcpReadResource(ctx, params)
	case method == "prompts/list" && len(s.mcpPrompts) > 0:
		return map[string]interface{}{"prompts": s.mcpPrompts}, nil
	case method == "prompts/get" && len(s.mcpPrompts) > 0:
		return s.mcpGetPrompt(ctx, params)
	}
	return nil, &rpcError{Code: rpcMethodNotFound, Message: "method not found: " + method}
}

func (s *server) mcpInitialize(params json.RawMessage) interface{} {
	var req struct {
		ProtocolVersion string `json:"protocolVersion"`
	}
	_ = json.Unmarshal(params, &req)

	version := mcpProtocolVersions[0]
	for _, supported := range mcpProtocolVersions {
		if req.ProtocolVersion == supported {
			version = supported
		}
	}

	// Only the features that have something registered are advertised.
	capabilities := make(map[string]interface{}, 3)
	if len(s.mcpTools) > 0 {
		capabilities["tools"] = struct{}{}
	}
	if len(s.mcpResources) > 0 {
		capabilities["resources"] = struct{}{}
	}
	if len(s.mcpPrompts) > 0 {
		capabilities["prompts"] = struct{}{}
	}

	name, serverVersion := s.mcp.Name, s.mcp.Version
	if name == "" {
		name = "crazyhttp"
	}
	if serverVersion == "" {
		serverVersion = "0.1.0"
	}
	return map[string]interface{}{
		"protocolVersion": version,
		"capabilities":    capabilities,
		"serverInfo":      map[string]string{"name": name, "version": serverVersion},
	}
}

func (s *server) mcpCallTool(ctx context.Context, params json.RawMessage) (interface{}, *rpcError) {
	var call struct {
		Name      string      `json:"name"`
		Arguments interface{} `json:"arguments"`
	}
	if err := json.Unmarshal(params, &call); err != nil {
		return nil, &rpcError{Code: rpcInvalidParams, Message: "invalid tool call"}
	}

	for i := range s.mcpTools {
		if s.mcpTools[i].Name != call.Name {
			continue
		}
		// A tool that fails is a result the model can read and react to,
		// not a protocol error.
		response, err := s.mcpTools[i].handler(ctx, call.Arguments)
		if err == nil {
			var text string
			if text, err = mcpText(response); err == nil {
				return map[string]interface{}{"content": []mcpContent{{Type: "text", Text: text}}}, nil
			}
		}
		return map[string]interface{}{
			"content": []mcpContent{{Type: "text", Text: err.Error()}},
			"isError": true,
		}, nil
	}
	return nil, &rpcError{Code: rpcInvalidParams, Message: "unknown tool: " + call.Name}
}

func (s *server) mcpReadResource(ctx context.Context, params json.RawMessage) (interface{}, *rpcError) {
	var read struct {
		URI string `json:"uri"`
	}
	if err := json.Unmarshal(params, &read); err != nil {
		return nil, &rpcError{Code: rpcInvalidParams, Message: "invalid resource read"}
	}

	for i := range s.mcpResources {
		resource := &s.mcpResources[i]
		if resource.URI != read.URI {
			continue
		}
		response, err := resource.handler(ctx, read.URI)
		if err != nil {
			return nil, &rpcError{Code: rpcInternalError, Message: err.Error()}
		}

		content := map[string]string{"uri": resource.URI}
		if resource.MimeType != "" {
			content["mimeType"] = resource.MimeType
		}
		switch v := response.(type) {
		case string:
			content["text"] = v
		case []byte:
			content["blob"] = base64.StdEncoding.EncodeToString(v)
		default:
			return nil, &rpcError{Code: rpcInternalError, Message: "resource handler must return a string or []byte"}
		}
		return map[string]interface{}{"contents": []map[string]string{content}}, nil
	}
	return nil, &rpcError{Code: rpcInvalidParams, Message: "unknown resource: " + read.URI}
}

func (s *server) mcpGetPrompt(ctx context.Context, params json.RawMessage) (interface{}, *rpcError) {
	var get struct {
		Name      string                 `json:"name"`
		Arguments map[string]interface{} `json:"arguments"`
	}
	if err := json.Unmarshal(params, &get); err != nil {
		return nil, &rpcError{Code: rpcInvalidParams, Message: "invalid prompt request"}
	}

	for i := range s.mcpPrompts {
		prompt := &s.mcpPrompts[i]
		if prompt.Name != get.Name {
			continue
		}
		for _, argument := range prompt.Arguments {
			if _, given := get.Arguments[argument.Name]; argument.Required && !given {
				return nil, &rpcError{Code: rpcInvalidParams, Message: "missing prompt argument: " + argument.Name}
			}
		}

		response, err := prompt.handler(ctx, get.Arguments)
		if err != nil {
			return nil, &rpcError{Code: rpcInternalError, Message: err.Error()}
		}

		var messages []types.MCPPromptMessage
		switch v := response.(type) {
		case string:
			messages = []types.MCPPromptMessage{{Role: "user", Text: v}}
		case []types.MCPPromptMessage:
			messages = v
		default:
			return nil, &rpcError{Code: rpcInternalError, Message: "prompt handler must return a string or []types.MCPPromptMessage"}
		}

		rendered := make([]map[string]interface{}, len(messages))
		for j, message := range messages {
			rendered[j] = map[string]interface{}{
				"role":    message.Role,
				"content": mcpContent{Type: "text", Text: message.Text},
			}
		}
		result := map[string]interface{}{"messages": rendered}
		if prompt.Description != "" {
			result["description"] = prompt.Description
		}
		return result, nil
	}
	return nil, &rpcError{Code: rpcInvalidParams, Message: "unknown prompt: " + get.Name}
}

// mcpText renders a tool result as the text a model reads: strings and
// bytes as they are, anything else as JSON.
func mcpText(response interface{}) (string, error) {
	switch v := response.(type) {
	case string:
		return v, nil
	case []byte:
		return string(v), nil
	}
	encoded, err := json.Marshal(response)
	return string(encoded), err
}
