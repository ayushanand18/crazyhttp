package server

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"runtime/debug"
	"sort"
	"strings"
	"time"

	"github.com/ayushanand18/crazyhttp/internal/config"
	"github.com/ayushanand18/crazyhttp/internal/tls"
	"github.com/ayushanand18/crazyhttp/internal/utils"
	"github.com/ayushanand18/crazyhttp/pkg/constants"
)

func (s *server) Initialize(ctx context.Context) error {
	if config.GetBool(ctx, "service.tls.generate_if_missing", true) && checkIfTlsCertificateIsMissing(ctx) {
		if err := tls.GenerateSelfSignedCert(ctx); err != nil {
			return fmt.Errorf("failed to generate self-signed certificate: %v", err)
		}
	}

	tlsConfig := tls.GenerateTLSConfig(ctx)
	root := &rootHandler{mux: s.mux, s: s}

	s.h3server.Handler = root
	s.h3server.TLSConfig = tlsConfig
	s.h3server.TLSConfig.NextProtos = []string{"h3"}

	h1Handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// if on H/1 advertise H/3
		w.Header().Set("Alt-Svc", fmt.Sprintf(`h3=":%s"; ma=2592000,h3-29=":%s"; ma=2592000`, s.h3server.Addr[strings.LastIndex(s.h3server.Addr, ":")+1:], s.h3server.Addr[strings.LastIndex(s.h3server.Addr, ":")+1:]))
		root.ServeHTTP(w, r)
	})
	s.http1Server.Handler = h1Handler
	s.http1ServerTLS.Handler = h1Handler
	s.http1ServerTLS.TLSConfig = tlsConfig

	return nil
}

func (s *server) ListenAndServe(ctx context.Context) error {
	utils.PrintStartBanner()

	// populate mux from routeMatchMap
	for pattern, methods := range s.routeMatchMap {
		// Browsers preflight with OPTIONS, which no route method matches.
		if _, owned := methods[constants.HttpMethodOptions]; s.cors != nil && !owned {
			s.mux.HandleFunc(pattern, s.preflightHandler(methods)).Methods(http.MethodOptions)
		}
		for httpMethod, m := range methods {
			m.timeout = resolveTimeout(ctx, pattern)
			s.mux.HandleFunc(pattern, s.instrument(string(httpMethod), pattern, func(w http.ResponseWriter, r *http.Request) {
				// call the right handler (streaming or normal)
				if m.options.IsStreamingResponse {
					streamingDefaultHandler(r.Context(), w, m.handler, m.decoder, m.encoder, r, m, s)
				} else {
					httpDefaultHandler(r.Context(), w, m.handler, m.decoder, m.encoder, r, m, s)
				}
			})).Methods(string(httpMethod))
		}
	}
	// Routes come out of a map; a fixed order keeps /metrics output stable.
	sort.Slice(s.metrics, func(i, j int) bool { return s.metrics[i].labels < s.metrics[j].labels })

	s.registerDocs()
	s.registerHealth()

	h3Enabled := config.GetBool(ctx, "service.http.h3.enabled", false)
	h1Enabled := config.GetBool(ctx, "service.http.h1.enabled", false)
	h1TLSEnabled := config.GetBool(ctx, "service.http.h1_ssl.enabled", false)
	mcpEnabled := config.GetBool(ctx, "service.mcp.enabled", false)
	if !h3Enabled && !h1Enabled && !h1TLSEnabled && !mcpEnabled {
		slog.WarnContext(ctx, "no listener is enabled, nothing will be served; set service.http.{h1,h1_ssl,h3}.enabled or service.mcp.enabled in configs/config.yaml")
	}

	// wire mux as the Handler for all servers
	tcpHandler := http.Handler(s.mux)
	if h3Enabled {
		tcpHandler = altSvcHandler(s.mux, s.h3server.Addr)
	}
	s.h3server.Handler = s.mux
	s.http1Server.Handler = tcpHandler
	s.http1ServerTLS.Handler = tcpHandler

	// Zero keeps net/http's default of no timeout. HTTP/3 has no equivalent;
	// its connections are bounded by QUIC's idle timeout.
	readTimeout := time.Duration(config.GetInt(ctx, "service.http.read_timeout_seconds", 0)) * time.Second
	writeTimeout := time.Duration(config.GetInt(ctx, "service.http.write_timeout_seconds", 0)) * time.Second
	s.http1Server.ReadTimeout, s.http1Server.WriteTimeout = readTimeout, writeTimeout
	s.http1ServerTLS.ReadTimeout, s.http1ServerTLS.WriteTimeout = readTimeout, writeTimeout

	errChan := make(chan error, 5)

	if config.GetBool(ctx, "service.admin.enabled", false) {
		s.adminServer.Handler = s.adminHandler()
		go func() {
			slog.InfoContext(ctx, "Starting admin server", "port", s.adminServer.Addr)
			errChan <- s.adminServer.ListenAndServe()
		}()
	}

	if mcpEnabled {
		s.mcpServer.Handler = s.mcpHandler()
		go func() {
			slog.InfoContext(ctx, "Starting MCP server", "port", s.mcpServer.Addr)
			errChan <- s.mcpServer.ListenAndServe()
		}()
	}

	if h3Enabled {
		go func() {
			slog.InfoContext(ctx, "Starting HTTP/3 server", "port", s.h3server.Addr)
			errChan <- s.h3server.ListenAndServe()
		}()
	}

	if h1Enabled {
		go func() {
			slog.InfoContext(ctx, "Starting HTTP/1.1 + Alt-Svc server", "port", s.http1Server.Addr)
			errChan <- s.http1Server.ListenAndServe()
		}()
	}

	if h1TLSEnabled {
		go func() {
			slog.InfoContext(ctx, "Starting HTTPS server", "port", s.http1ServerTLS.Addr)
			errChan <- s.http1ServerTLS.ListenAndServeTLS("", "")
		}()
	}

	// Serve until a listener fails or the caller cancels: cancellation is a
	// graceful shutdown, not an error.
	select {
	case err := <-errChan:
		return err
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := s.Shutdown(shutdownCtx); err != nil {
			return err
		}
		return ctx.Err()
	}
}

// Shutdown gracefully drains every listener this server started: the
// HTTP/1.1 servers stop accepting and finish in-flight requests within the
// given context, and the HTTP/3 server is closed.
func (s *server) Shutdown(ctx context.Context) error {
	var firstErr error
	if err := s.http1Server.Shutdown(ctx); err != nil {
		firstErr = err
	}
	if err := s.http1ServerTLS.Shutdown(ctx); err != nil && firstErr == nil {
		firstErr = err
	}
	if err := s.adminServer.Shutdown(ctx); err != nil && firstErr == nil {
		firstErr = err
	}
	if err := s.mcpServer.Shutdown(ctx); err != nil && firstErr == nil {
		firstErr = err
	}
	if err := s.h3server.Close(); err != nil && firstErr == nil {
		firstErr = err
	}
	return firstErr
}

// registerHealth wires the default liveness endpoint. A user route that
// already owns /health wins, exactly like the generated docs paths.
func (s *server) registerHealth() {
	if s.healthDisabled {
		return
	}
	if _, taken := s.routeMatchMap["/health"]; taken {
		slog.Warn("skipping default health endpoint, path already registered", "path", "/health")
		return
	}
	s.mux.HandleFunc("/health", s.handleHealth).Methods(http.MethodGet)
}

func (s *server) handleHealth(w http.ResponseWriter, r *http.Request) {
	if len(s.healthChecks) > 0 {
		s.runHealthChecks(w, r)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(`{"status":"ok"}`))
}

func (s *server) GET(url string) Method {
	return NewMethod(constants.HttpMethodGet, url, s)
}

func (s *server) POST(url string) Method {
	return NewMethod(constants.HttpMethodPost, url, s)

}
func (s *server) PUT(url string) Method {
	return NewMethod(constants.HttpMethodPut, url, s)
}

func (s *server) PATCH(url string) Method {
	return NewMethod(constants.HttpMethodPatch, url, s)
}

func (s *server) DELETE(url string) Method {
	return NewMethod(constants.HttpMethodDelete, url, s)
}

func (s *server) HEAD(url string) Method {
	return NewMethod(constants.HttpMethodHead, url, s)
}

func (s *server) OPTIONS(url string) Method {
	return NewMethod(constants.HttpMethodOptions, url, s)
}

func (s *server) CONNECT(url string) Method {
	return NewMethod(constants.HttpMethodConnect, url, s)
}

func (s *server) TRACE(url string) Method {
	return NewMethod(constants.HttpMethodTrace, url, s)
}

func (s *server) WebSocket(url string) WebSocket {
	return NewWebsocket(url, s)
}

// serve the HTTP request, and provide a response
func (h *rootHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	defer func() {
		if err := recover(); err != nil {
			http.Error(w, "Internal Server Error", http.StatusInternalServerError)
			slog.ErrorContext(r.Context(), "panic recovered: %v\n%s", err, debug.Stack())
		}
	}()
	for k, v := range injectConstantHeaders() {
		w.Header().Set(k, v)
	}
	DumpRequest(r)

	h.mux.ServeHTTP(w, r)
}
