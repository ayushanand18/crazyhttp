package server

import (
	"fmt"
	"net/http"

	"github.com/ayushanand18/crazyhttp/pkg/types"
	"github.com/gorilla/mux"
)

type responseRecorder struct {
	http.ResponseWriter
	status int
	wrote  bool
	bytes  int
}

func (r *responseRecorder) WriteHeader(statusCode int) {
	r.status = statusCode
	r.wrote = true
	r.ResponseWriter.WriteHeader(statusCode)
}

func (r *responseRecorder) Write(b []byte) (int, error) {
	r.wrote = true
	n, err := r.ResponseWriter.Write(b)
	r.bytes += n
	return n, err
}

// Unwrap lets http.ResponseController reach the underlying writer.
func (r *responseRecorder) Unwrap() http.ResponseWriter {
	return r.ResponseWriter
}

func (r *responseRecorder) Flush() {
	if flusher, ok := r.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	} else {
		fmt.Println("http.Flusher unsupported for ResponseWriter")
	}
}

type rootHandler struct {
	mux *mux.Router
	s   *server
}

// Use registers a request middleware that runs for every HTTP route on this
// server, before any per-route WithBeforeServe middleware and in the order
// the Use calls were made:
//
//	server.Use(requestLogger).Use(crazyserver.JWTAuth(secret))
func (s *server) Use(middleware types.HttpRequestMiddleware) HttpServer {
	s.useMiddlewares = append(s.useMiddlewares, middleware)
	return s
}

// WithSecurity is Use for an auth middleware whose scheme should appear in
// the OpenAPI document as a requirement on every route:
//
//	server.WithSecurity(types.SecurityBearer, crazyserver.JWTAuth(secret))
func (s *server) WithSecurity(scheme types.SecurityScheme, middleware types.HttpRequestMiddleware) HttpServer {
	s.security = append(s.security, scheme)
	return s.Use(middleware)
}

// UseResponse registers a response middleware that runs for every HTTP
// route on this server, after any per-route WithAfterServe middleware.
func (s *server) UseResponse(middleware types.HttpResponseMiddleware) HttpServer {
	s.useResponseMiddlewares = append(s.useResponseMiddlewares, middleware)
	return s
}

// WithCORS enables cross-origin resource sharing for every route using the
// supplied policy. When it is never called, responses carry no CORS headers.
func (s *server) WithCORS(opts types.CORSOptions) HttpServer {
	s.cors = &opts
	return s
}

// WithCSRF enables double-submit-cookie CSRF protection for every route.
func (s *server) WithCSRF(opts types.CSRFOptions) HttpServer {
	s.csrf = &opts
	return s
}

// DisableHealth removes the default GET /health endpoint that ListenAndServe
// registers when no user route owns that path.
func (s *server) DisableHealth() HttpServer {
	s.healthDisabled = true
	return s
}
