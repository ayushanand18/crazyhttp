package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ayushanand18/crazyhttp/internal/ratelimiter"
	"github.com/ayushanand18/crazyhttp/pkg/constants"
	"github.com/ayushanand18/crazyhttp/pkg/types"
	"github.com/gorilla/mux"
)

func noBody(ctx context.Context, r *http.Request) (context.Context, interface{}, error) {
	return ctx, nil, nil
}

func okHandler(ctx context.Context, req interface{}) (interface{}, error) {
	return "ok", nil
}

func serve(m *method, s *server, req *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	httpDefaultHandler(req.Context(), rec, m.handler, m.decoder, m.encoder, req, m, s)
	return rec
}

func TestUseMiddleware_RunsBeforeRouteMiddleware(t *testing.T) {
	var order []string
	mark := func(name string) types.HttpRequestMiddleware {
		return func(ctx context.Context, req interface{}) (context.Context, interface{}, error) {
			order = append(order, name)
			return ctx, req, nil
		}
	}

	s := &server{}
	s.Use(mark("server"))

	m := &method{handler: okHandler, decoder: noBody}
	m.beforeServeMiddlewares = []types.HttpRequestMiddleware{mark("route")}

	rec := serve(m, s, httptest.NewRequest(http.MethodGet, "/test", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	if len(order) != 2 || order[0] != "server" || order[1] != "route" {
		t.Fatalf("expected [server route], got %v", order)
	}
}

func TestUseMiddleware_ErrorStopsHandler(t *testing.T) {
	s := &server{}
	s.Use(BasicAuth(map[string]string{"ada": "lovelace"}))

	called := false
	m := &method{decoder: noBody, handler: func(ctx context.Context, req interface{}) (interface{}, error) {
		called = true
		return "ok", nil
	}}

	rec := serve(m, s, httptest.NewRequest(http.MethodGet, "/test", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", rec.Code)
	}
	if called {
		t.Fatal("handler must not run when middleware rejects")
	}
}

type validatedPayload struct {
	Name  string `json:"name" validate:"required,min=2"`
	Email string `json:"email" validate:"required,email"`
}

func TestValidation_RejectsBadPayloadWith422(t *testing.T) {
	m := &method{
		handler:     okHandler,
		inputSchema: validatedPayload{},
		options:     types.MethodOptions{ValidateRequest: true},
	}
	req := httptest.NewRequest(http.MethodPost, "/users", strings.NewReader(`{"name":"A","email":"nope"}`))
	rec := serve(m, &server{}, req)

	if rec.Code != 422 {
		t.Fatalf("expected 422, got %d body=%s", rec.Code, rec.Body.String())
	}
	var body struct {
		Error  string            `json:"error"`
		Fields map[string]string `json:"fields"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("422 body is not JSON: %v", err)
	}
	if body.Fields["name"] != "min" || body.Fields["email"] != "email" {
		t.Errorf("unexpected field errors: %v", body.Fields)
	}
}

func TestValidation_AcceptsGoodPayload(t *testing.T) {
	m := &method{
		handler:     okHandler,
		inputSchema: validatedPayload{},
		options:     types.MethodOptions{ValidateRequest: true},
	}
	req := httptest.NewRequest(http.MethodPost, "/users", strings.NewReader(`{"name":"Ada","email":"ada@example.com"}`))
	rec := serve(m, &server{}, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d body=%s", rec.Code, rec.Body.String())
	}
}

func TestRateLimit_Returns429(t *testing.T) {
	m := &method{
		handler:     okHandler,
		decoder:     noBody,
		rateLimiter: ratelimiter.NewRateLimiter(1, time.Minute),
	}
	s := &server{}

	first := serve(m, s, httptest.NewRequest(http.MethodGet, "/test", nil))
	if first.Code != http.StatusOK {
		t.Fatalf("first request: expected 200, got %d", first.Code)
	}
	second := serve(m, s, httptest.NewRequest(http.MethodGet, "/test", nil))
	if second.Code != http.StatusTooManyRequests {
		t.Fatalf("second request: expected 429, got %d", second.Code)
	}
}

func TestEndpointTimeout_Returns504WhenHandlerExceedsDeadline(t *testing.T) {
	m := &method{
		decoder: noBody,
		timeout: 50 * time.Millisecond,
		handler: func(ctx context.Context, req interface{}) (interface{}, error) {
			time.Sleep(200 * time.Millisecond)
			return "ok", nil
		},
	}
	start := time.Now()
	rec := serve(m, &server{}, httptest.NewRequest(http.MethodGet, "/slow", nil))
	if rec.Code != http.StatusGatewayTimeout {
		t.Fatalf("expected 504, got %d", rec.Code)
	}
	if elapsed := time.Since(start); elapsed < 150*time.Millisecond {
		t.Fatalf("expected handler to run to completion (~200ms), returned in %v", elapsed)
	}
}

func TestEndpointTimeout_ContextAwareHandlerAlsoReturns504(t *testing.T) {
	m := &method{
		decoder: noBody,
		timeout: 50 * time.Millisecond,
		handler: func(ctx context.Context, req interface{}) (interface{}, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		},
	}
	start := time.Now()
	rec := serve(m, &server{}, httptest.NewRequest(http.MethodGet, "/slow", nil))
	if rec.Code != http.StatusGatewayTimeout {
		t.Fatalf("expected 504, got %d", rec.Code)
	}
	if elapsed := time.Since(start); elapsed > 150*time.Millisecond {
		t.Fatalf("expected cooperative handler to stop at deadline, took %v", elapsed)
	}
}

func TestEndpointTimeout_DisabledWhenZeroAndFastHandlerPasses(t *testing.T) {
	slow := &method{
		decoder: noBody,
		handler: func(ctx context.Context, req interface{}) (interface{}, error) {
			time.Sleep(100 * time.Millisecond)
			return "ok", nil
		},
	}
	rec := serve(slow, &server{}, httptest.NewRequest(http.MethodGet, "/test", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("no timeout: expected 200, got %d", rec.Code)
	}

	fast := &method{decoder: noBody, timeout: time.Second, handler: okHandler}
	rec = serve(fast, &server{}, httptest.NewRequest(http.MethodGet, "/test", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("fast handler with timeout: expected 200, got %d", rec.Code)
	}
}

func TestRequestID_PropagatedAndEchoed(t *testing.T) {
	var seen string
	m := &method{decoder: noBody, handler: func(ctx context.Context, req interface{}) (interface{}, error) {
		seen, _ = ctx.Value(constants.RequestID).(string)
		return "ok", nil
	}}

	req := httptest.NewRequest(http.MethodGet, "/test", nil)
	req.Header.Set("X-Request-ID", "req-123")
	rec := serve(m, &server{}, req)

	if seen != "req-123" {
		t.Errorf("handler must see the client request id, got %q", seen)
	}
	if rec.Header().Get("X-Request-ID") != "req-123" {
		t.Errorf("response must echo X-Request-ID, got %q", rec.Header().Get("X-Request-ID"))
	}

	// Without a client header, an ID is still generated and consistent.
	seen = ""
	rec = serve(m, &server{}, httptest.NewRequest(http.MethodGet, "/test", nil))
	if seen == "" || rec.Header().Get("X-Request-ID") != seen {
		t.Errorf("generated id must reach handler and response, seen=%q header=%q", seen, rec.Header().Get("X-Request-ID"))
	}
}

func TestCORS_OffByDefault_OnWhenConfigured(t *testing.T) {
	m := &method{handler: okHandler, decoder: noBody}

	req := httptest.NewRequest(http.MethodGet, "/test", nil)
	req.Header.Set("Origin", "https://app.example.com")
	rec := serve(m, &server{}, req)
	if rec.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatal("no CORS headers must be sent when CORS is not configured")
	}

	s := &server{}
	s.WithCORS(types.CORSOptions{
		AllowedOrigins:   []string{"https://app.example.com"},
		AllowedMethods:   []string{"GET", "POST"},
		AllowCredentials: true,
	})
	req = httptest.NewRequest(http.MethodGet, "/test", nil)
	req.Header.Set("Origin", "https://app.example.com")
	rec = serve(m, s, req)
	if rec.Header().Get("Access-Control-Allow-Origin") != "https://app.example.com" {
		t.Errorf("expected allowed origin echoed, got %q", rec.Header().Get("Access-Control-Allow-Origin"))
	}

	// A disallowed origin gets no allowance header.
	req = httptest.NewRequest(http.MethodGet, "/test", nil)
	req.Header.Set("Origin", "https://evil.example.com")
	rec = serve(m, s, req)
	if rec.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Error("disallowed origin must not receive CORS headers")
	}
}

func TestCORS_PreflightAnsweredWithoutHandler(t *testing.T) {
	s := &server{}
	s.WithCORS(types.CORSOptions{AllowedOrigins: []string{"*"}, AllowedMethods: []string{"GET"}})

	called := false
	m := &method{decoder: noBody, handler: func(ctx context.Context, req interface{}) (interface{}, error) {
		called = true
		return "ok", nil
	}}

	req := httptest.NewRequest(http.MethodOptions, "/test", nil)
	req.Header.Set("Origin", "https://app.example.com")
	req.Header.Set("Access-Control-Request-Method", "GET")
	rec := serve(m, s, req)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("expected 204 preflight, got %d", rec.Code)
	}
	if called {
		t.Fatal("preflight must not reach the handler")
	}
}

func TestCSRF_DoubleSubmit(t *testing.T) {
	s := &server{}
	s.WithCSRF(types.CSRFOptions{})
	m := &method{handler: okHandler, decoder: noBody}

	// Safe method: passes and issues the cookie.
	rec := serve(m, s, httptest.NewRequest(http.MethodGet, "/form", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET: expected 200, got %d", rec.Code)
	}
	var token string
	for _, c := range rec.Result().Cookies() {
		if c.Name == "csrf_token" {
			token = c.Value
		}
	}
	if token == "" {
		t.Fatal("GET must set the csrf_token cookie")
	}

	// Unsafe method without the header: rejected.
	req := httptest.NewRequest(http.MethodPost, "/form", nil)
	req.AddCookie(&http.Cookie{Name: "csrf_token", Value: token})
	rec = serve(m, s, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("POST without token header: expected 403, got %d", rec.Code)
	}

	// Unsafe method echoing the token: passes.
	req = httptest.NewRequest(http.MethodPost, "/form", nil)
	req.AddCookie(&http.Cookie{Name: "csrf_token", Value: token})
	req.Header.Set("X-CSRF-Token", token)
	rec = serve(m, s, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST with token header: expected 200, got %d", rec.Code)
	}
}

func TestHealth_DefaultEndpointAndUserOverride(t *testing.T) {
	s := &server{mux: mux.NewRouter(), routeMatchMap: make(map[string]map[constants.HttpMethodTypes]*method)}
	s.registerHealth()

	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/health", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"ok"`) {
		t.Fatalf("expected ok health response, got %d %s", rec.Code, rec.Body.String())
	}

	// A user route on /health wins over the default.
	s2 := &server{mux: mux.NewRouter(), routeMatchMap: make(map[string]map[constants.HttpMethodTypes]*method)}
	s2.routeMatchMap["/health"] = map[constants.HttpMethodTypes]*method{constants.HttpMethodGet: {}}
	s2.registerHealth()
	rec = httptest.NewRecorder()
	s2.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/health", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("user-owned /health must not be shadowed, got %d", rec.Code)
	}
}

func TestShutdown_NotStartedIsNoop(t *testing.T) {
	s := &server{}
	if err := s.Shutdown(context.Background()); err != nil {
		t.Fatalf("shutdown of a never-started server must succeed, got %v", err)
	}
}

func TestListenAndServe_ContextCancelShutsDown(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	s := NewHttpServer(ctx).(*server)

	done := make(chan error, 1)
	go func() { done <- s.ListenAndServe(ctx) }()

	// No listeners are enabled without a config file in this package, so the
	// server sits idle until cancellation proves the graceful path.
	time.Sleep(50 * time.Millisecond)
	cancel()

	select {
	case err := <-done:
		if err != context.Canceled {
			t.Fatalf("expected context.Canceled after cancel, got %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("ListenAndServe did not return after context cancellation")
	}
}
