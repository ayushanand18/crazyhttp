package types

import (
	"context"
	"log/slog"
	"net/http"
)

type MethodOptions struct {
	IsStreamingResponse bool
	AllowedOrigins      []string
	ValidateRequest bool
}

// CORSOptions specifies cross-origin resource sharing behaviour. It is
// applied server-wide via the server's WithCORS method; per-route
// AllowedOrigins still take precedence for the origin check.
//
// Fields
//
//	AllowedOrigins:   Origins allowed to read responses ("*", exact, glob
//	                  or /regex/ patterns, as in MethodOptions).
//	AllowedMethods:   Methods advertised on preflight responses.
//	AllowedHeaders:   Headers advertised on preflight responses.
//	AllowCredentials: Whether to send Access-Control-Allow-Credentials.
//	MaxAgeSeconds:    Preflight cache lifetime advertised to browsers.
type CORSOptions struct {
	AllowedOrigins   []string
	AllowedMethods   []string
	AllowedHeaders   []string
	AllowCredentials bool
	MaxAgeSeconds    int
}

// CSRFOptions specifies double-submit-cookie CSRF protection, applied
// server-wide via the server's WithCSRF method. Safe methods receive the
// cookie when it is missing; unsafe methods must repeat its value in the
// configured header.
//
// Fields
//
//	CookieName: Cookie carrying the token. Defaults to "csrf_token".
//	HeaderName: Header that must echo the token. Defaults to "X-CSRF-Token".
//	Secure:     Whether the cookie is marked Secure (HTTPS only).
type CSRFOptions struct {
	CookieName string
	HeaderName string
	Secure     bool
}

// OAuthOptions configures verification of OAuth 2.0 / OpenID Connect access
// tokens against the identity provider's published signing keys.
//
// Fields
//
//	JWKSURL:                The provider's JWKS endpoint. Required.
//	Issuer:                 Expected "iss" claim. Empty skips the check.
//	Audience:               Expected entry in the "aud" claim. Empty skips the check.
//	RefreshIntervalSeconds: How long fetched keys are trusted before they are
//	                        fetched again. Defaults to 3600.
//	HTTPClient:             Client used to fetch the keys. Defaults to a client
//	                        with a 10 second timeout.
type OAuthOptions struct {
	JWKSURL                string
	Issuer                 string
	Audience               string
	RefreshIntervalSeconds int
	HTTPClient             *http.Client
}

// ObservabilityOptions selects what the server records about every request.
// Everything is off by default and costs nothing when off.
//
// Fields
//
//	Metrics:   Count requests and time them per route. Served in Prometheus
//	           text format at /metrics on the admin listener.
//	Tracing:   Start an OpenTelemetry server span per request, continuing the
//	           caller's trace. Uses the global tracer provider and propagator,
//	           so spans are only exported once the application installs an SDK.
//	AccessLog: Write one structured log line per request through log/slog.
//	LogLevel:  The level variable of the application's own slog handler. The
//	           admin listener's /debug/loglevel endpoint changes it. When nil,
//	           the endpoint changes the level of slog's default handler.
type ObservabilityOptions struct {
	Metrics   bool
	Tracing   bool
	AccessLog bool
	LogLevel  *slog.LevelVar
}

// HealthCheckFunc probes one dependency (a database, a cache, a downstream
// service). It should honour ctx and return nil when the dependency is
// usable.
type HealthCheckFunc func(ctx context.Context) error

// SecurityScheme describes how a route is authenticated, for the generated
// OpenAPI document. Use SecurityBasic, SecurityBearer or SecurityAPIKey for
// the built-in auth middleware.
//
// Fields
//
//	Name:         Key of the scheme in the document, e.g. "bearerAuth".
//	Type:         "http" or "apiKey".
//	Scheme:       For "http": "basic" or "bearer".
//	BearerFormat: For bearer tokens: a hint such as "JWT".
//	In:           For "apiKey": where the key travels, e.g. "header".
//	ParamName:    For "apiKey": the name of that header.
type SecurityScheme struct {
	Name         string
	Type         string
	Scheme       string
	BearerFormat string
	In           string
	ParamName    string
}

var (
	SecurityBasic  = SecurityScheme{Name: "basicAuth", Type: "http", Scheme: "basic"}
	SecurityBearer = SecurityScheme{Name: "bearerAuth", Type: "http", Scheme: "bearer", BearerFormat: "JWT"}
)

// SecurityAPIKey describes an API key sent in the given request header.
func SecurityAPIKey(header string) SecurityScheme {
	return SecurityScheme{Name: "apiKeyAuth", Type: "apiKey", In: "header", ParamName: header}
}

// MCPOptions identifies the server to Model Context Protocol clients.
//
// Fields
//
//	Name:           Server name reported to clients. Defaults to "crazyhttp".
//	Version:        Server version reported to clients. Defaults to "0.1.0".
//	AllowedOrigins: Browser origins allowed to call the MCP endpoint, in the
//	                same pattern syntax as CORSOptions. Origins on localhost
//	                are always allowed; every other origin is refused unless
//	                listed here.
type MCPOptions struct {
	Name           string
	Version        string
	AllowedOrigins []string
}

// MCPTool describes a tool a model can call.
//
// Fields
//
//	Name:        Unique tool name.
//	Description: What the tool does, written for the model.
//	InputSchema: A sample value (usually a struct) whose type describes the
//	             tool's arguments, as with WithInputSchema. Nil means the tool
//	             takes no arguments.
type MCPTool struct {
	Name        string
	Description string
	InputSchema interface{}
}

// MCPResource describes a piece of content a client can read by URI.
type MCPResource struct {
	URI         string `json:"uri"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	MimeType    string `json:"mimeType,omitempty"`
}

// MCPPrompt describes a reusable prompt template and the arguments it takes.
type MCPPrompt struct {
	Name        string              `json:"name"`
	Description string              `json:"description,omitempty"`
	Arguments   []MCPPromptArgument `json:"arguments,omitempty"`
}

type MCPPromptArgument struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Required    bool   `json:"required,omitempty"`
}

// MCPPromptMessage is one message of a rendered prompt. Role is "user" or
// "assistant".
type MCPPromptMessage struct {
	Role string
	Text string
}

// HandlerFunc defines a function for serving HTTP requests.
//
// Parameters
//
//	ctx:   The request-scoped context carrying deadlines, cancellation signals,
//	       and other metadata.
//	req:   The decoded HTTP request payload. Implementations should type-assert
//	       this to the expected struct for the endpoint.
//
// Returns
//
//	resp:  The response object to be encoded and sent back to the client.
//	err:   A non-nil error if the request could not be processed successfully.
type HandlerFunc func(context.Context, interface{}) (interface{}, error)

// HttpDecoder defines a function type for decoding HTTP requests into
// a Go value suitable for a handler.
//
// Parameters
//
//	ctx: The request-scoped context carrying deadlines, cancellation signals,
//	     and other metadata.
//	r:   The incoming HTTP request to decode.
//
// Returns
//
//	request: The decoded request object. Implementations should return a struct
//	         or value appropriate for the handler.
//	err:     A non-nil error if the request could not be decoded successfully.
type HttpDecoder func(ctx context.Context, r *http.Request) (outCtx context.Context, request interface{}, err error)

// HttpEncoder defines a function type for encoding a response object
// into HTTP headers and a body suitable for sending to the client.
//
// Parameters
//
//	ctx:      The request-scoped context carrying deadlines, cancellation signals,
//	          and other metadata.
//	response: The response object returned by the handler to be encoded.
//
// Returns
//
//	headers: HTTP headers to be included in the response.
//	body:    The encoded response body as a byte slice.
//	err:     A non-nil error if the response could not be encoded successfully.
type HttpEncoder func(ctx context.Context, response interface{}, reqErr error) (headers map[string][]string, body []byte, err error)

// HttpRequestMiddleware defines a function type for processing or transforming
// incoming HTTP requests before they reach the handler.
//
// Parameters
//
//	ctx:             The request-scoped context carrying deadlines, cancellation signals,
//	                 and other metadata.
//	incomingRequest: The decoded request object received from the client.
//
// Returns
//
//	outgoingContext: The context to be passed to the handler, potentially updated.
//	outgoingRequest: The request object to be passed to the handler, potentially transformed.
//	err:             A non-nil error if the middleware fails and the request
//	                 should not be processed further.
type HttpRequestMiddleware func(ctx context.Context, incomingRequest interface{}) (outgoingContext context.Context, outgoingRequest interface{}, err error)

// HttpResponseMiddleware defines a function type for processing or transforming
// the response object after it has been generated by the handler but before
// it is encoded and sent to the client.
//
// Parameters
//
//	ctx:              The request-scoped context carrying deadlines, cancellation signals,
//	                  and other metadata.
//	incomingResponse: The response object returned by the handler.
//
// Returns
//
//	outgoingResponse: The response object to be sent to the client, potentially modified.
//	err:              A non-nil error if the middleware fails and the response
//	                  should not be sent.
type HttpResponseMiddleware func(ctx context.Context, incomingResponse interface{}) (outgoingResponse interface{}, err error)

// RateLimitOptions specifies configuration settings for applying rate limiting
// to HTTP requests.
//
// Fields
//
//	Limit:                   Maximum number of requests allowed within the specified
//	                          bucket duration.
//	BucketDurationInSeconds:  Length of the rate-limit window in seconds during which
//	                          the Limit applies.
//	ContextKey:               Context key whose associated value is used to identify
//	                          the client (e.g., user ID or IP address) for rate limiting.
type RateLimitOptions struct {
	Limit                   int    // number of requests allowed in the given duration
	BucketDurationInSeconds int64  // duration in seconds for which the limit is applicable
	ContextKey              string // key in context which will be checked for rate limiting
}

// WebSocketOption defines configuration options for a WebSocket endpoint.
//
// Fields
//
//	AllowedOrigins: A list of allowed origin URLs for incoming WebSocket
//	                upgrade requests. If empty, no origin restriction is applied.
type WebSocketOption struct {
	AllowedOrigins []string
}

// WebsocketHandlerFunc defines a function type for handling a WebSocket
// connection after it has been successfully upgraded.
//
// Parameters
//
//	ctx: The request-scoped context carrying deadlines, cancellation signals,
//	     and other metadata for the lifetime of the WebSocket session.
//
// Returns
//
//	err: A non-nil error if the WebSocket session encounters a failure or
//	     needs to be terminated.
type WebsocketHandlerFunc func(context.Context) error
