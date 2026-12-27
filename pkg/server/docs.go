package server

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/ayushanand18/crazyhttp/pkg/types"
)

// EnableDocs turns on the automatically generated API documentation. Once
// enabled, ListenAndServe serves the OpenAPI document and a Swagger UI that
// renders it, both derived from the routes registered on the server.
//
//	server.EnableDocs(types.DocsOptions{Title: "My API", Version: "1.0.0"})
//
// With no paths configured the document is served at "/openapi.json" and
// the UI at "/docs", mirroring FastAPI.
func (s *server) EnableDocs(opts types.DocsOptions) HttpServer {
	s.docsEnabled = true
	s.docs = opts
	return s
}

func (s *server) openAPIPath() string {
	if s.docs.OpenAPIPath != "" {
		return s.docs.OpenAPIPath
	}
	return "/openapi.json"
}

func (s *server) docsPath() string {
	if s.docs.DocsPath != "" {
		return s.docs.DocsPath
	}
	return "/docs"
}

// registerDocs wires the documentation endpoints into the mux. It is called
// from ListenAndServe after user routes are registered; a user route that
// already owns either path wins and the generated handler is skipped.
func (s *server) registerDocs() {
	if !s.docsEnabled {
		return
	}

	openAPIPath := s.openAPIPath()
	docsPath := s.docsPath()

	if _, taken := s.routeMatchMap[openAPIPath]; taken {
		slog.Warn("skipping generated OpenAPI endpoint, path already registered", "path", openAPIPath)
	} else {
		s.mux.HandleFunc(openAPIPath, s.handleOpenAPI).Methods(http.MethodGet)
	}

	if _, taken := s.routeMatchMap[docsPath]; taken {
		slog.Warn("skipping generated docs UI, path already registered", "path", docsPath)
	} else {
		s.mux.HandleFunc(docsPath, s.handleDocsUI).Methods(http.MethodGet)
	}
}

func (s *server) handleOpenAPI(w http.ResponseWriter, r *http.Request) {
	spec := buildOpenAPISpec(s)
	body, err := json.Marshal(spec)
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		slog.ErrorContext(r.Context(), "error encoding OpenAPI document", "err", err)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_, _ = w.Write(body)
}

func (s *server) handleDocsUI(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprintf(w, swaggerUIHTML, s.openAPIPath())
}

// swaggerUIHTML is a minimal page that renders the OpenAPI document with
// Swagger UI. The assets load from a CDN so the library carries no embedded
// files; the document itself is always served locally by handleOpenAPI.
const swaggerUIHTML = `<!DOCTYPE html>
<html lang="en">
<head>
  <meta charset="utf-8" />
  <meta name="viewport" content="width=device-width, initial-scale=1" />
  <title>crazyhttp — API docs</title>
  <link rel="stylesheet" href="https://cdn.jsdelivr.net/npm/swagger-ui-dist@5/swagger-ui.css" />
</head>
<body>
  <div id="swagger-ui"></div>
  <script src="https://cdn.jsdelivr.net/npm/swagger-ui-dist@5/swagger-ui-bundle.js" crossorigin></script>
  <script>
    window.onload = () => {
      window.ui = SwaggerUIBundle({ url: '%s', dom_id: '#swagger-ui' });
    };
  </script>
</body>
</html>
`
