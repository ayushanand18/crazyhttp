package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ayushanand18/crazyhttp/internal/ratelimiter"
	"github.com/ayushanand18/crazyhttp/pkg/constants"
	"github.com/ayushanand18/crazyhttp/pkg/types"
	"github.com/gorilla/mux"
	gws "github.com/gorilla/websocket"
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
	if elapsed := time.Since(start); elapsed > 150*time.Millisecond {
		t.Fatalf("expected 504 at the 50ms deadline, returned in %v", elapsed)
	}
}

func TestEndpointTimeout_AbandonedHandlerDoesNotLeakIntoLaterRequests(t *testing.T) {
	release := make(chan struct{})
	stuck := &method{
		decoder: noBody,
		timeout: 20 * time.Millisecond,
		handler: func(ctx context.Context, req interface{}) (interface{}, error) {
			<-release
			return "late", nil
		},
	}
	if rec := serve(stuck, &server{}, httptest.NewRequest(http.MethodGet, "/slow", nil)); rec.Code != http.StatusGatewayTimeout {
		t.Fatalf("expected 504, got %d", rec.Code)
	}

	// Let the abandoned handler finish, then make sure its late result is
	// not handed to a request that reuses the pooled job.
	close(release)
	time.Sleep(20 * time.Millisecond)
	fast := &method{decoder: noBody, timeout: time.Second, handler: okHandler}
	for i := 0; i < 50; i++ {
		if rec := serve(fast, &server{}, httptest.NewRequest(http.MethodGet, "/test", nil)); rec.Code != http.StatusOK || rec.Body.String() != "ok" {
			t.Fatalf("expected 200 ok, got %d %q", rec.Code, rec.Body.String())
		}
	}
}

func TestEndpointTimeout_HandlerPanicIs500(t *testing.T) {
	m := &method{
		decoder: noBody,
		timeout: time.Second,
		handler: func(ctx context.Context, req interface{}) (interface{}, error) { panic("boom") },
	}
	if rec := serve(m, &server{}, httptest.NewRequest(http.MethodGet, "/test", nil)); rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500, got %d", rec.Code)
	}
}

func TestDefaultDecoder_EmptyBodyRunsHandlerAndMalformedJSONIs400(t *testing.T) {
	called := false
	m := &method{handler: func(ctx context.Context, req interface{}) (interface{}, error) {
		called = true
		return "ok", nil
	}}

	rec := serve(m, &server{}, httptest.NewRequest(http.MethodGet, "/test", nil))
	if rec.Code != http.StatusOK || rec.Body.String() != "ok" || !called {
		t.Fatalf("empty body: expected handler response, got %d %q", rec.Code, rec.Body.String())
	}

	called = false
	rec = serve(m, &server{}, httptest.NewRequest(http.MethodPost, "/test", strings.NewReader(`{"name":`)))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("malformed JSON: expected 400, got %d", rec.Code)
	}
	if called {
		t.Fatal("malformed JSON must not reach the handler")
	}
}

func TestPreflightHandler_AnswersForRegisteredMethodOnly(t *testing.T) {
	s := &server{}
	s.WithCORS(types.CORSOptions{AllowedOrigins: []string{"https://app.example.com"}, AllowedMethods: []string{"POST"}})
	handler := s.preflightHandler(map[constants.HttpMethodTypes]*method{constants.HttpMethodPost: {}})

	preflight := func(origin, method string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodOptions, "/items", nil)
		req.Header.Set("Origin", origin)
		req.Header.Set("Access-Control-Request-Method", method)
		rec := httptest.NewRecorder()
		handler(rec, req)
		return rec
	}

	rec := preflight("https://app.example.com", "POST")
	if rec.Code != http.StatusNoContent || rec.Header().Get("Access-Control-Allow-Origin") != "https://app.example.com" {
		t.Fatalf("allowed preflight: got %d, headers %v", rec.Code, rec.Header())
	}
	if rec := preflight("https://evil.example.com", "POST"); rec.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatal("disallowed origin must get no CORS headers")
	}
	if rec := preflight("https://app.example.com", "DELETE"); rec.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatal("unregistered method must get no CORS headers")
	}

	rec = httptest.NewRecorder()
	handler(rec, httptest.NewRequest(http.MethodOptions, "/items", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("plain OPTIONS: expected 405, got %d", rec.Code)
	}
}

func TestAltSvcHandler_AdvertisesHTTP3Port(t *testing.T) {
	handler := altSvcHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}), "0.0.0.0:4441")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if got := rec.Header().Get("Alt-Svc"); got != `h3=":4441"; ma=2592000` {
		t.Fatalf("unexpected Alt-Svc %q", got)
	}
}

func TestRemoteHost_KeepsWholeIPv6Address(t *testing.T) {
	cases := map[string]string{
		"203.0.113.7:51234":   "203.0.113.7",
		"[2001:db8::1]:51234": "2001:db8::1",
		"[2001:db8::2]:51234": "2001:db8::2",
		"[fe80::1%en0]:443":   "fe80::1%en0",
		"no-port":             "no-port",
	}
	for addr, want := range cases {
		if got := remoteHost(addr); got != want {
			t.Errorf("remoteHost(%q) = %q, want %q", addr, got, want)
		}
	}
}

func basicAuthHeader(user, pass string) string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(user+":"+pass))
}

func TestStreaming_ServerWideAuth(t *testing.T) {
	s := &server{}
	s.Use(BasicAuth(map[string]string{"ada": "secret"}))
	m := &method{
		options: types.MethodOptions{IsStreamingResponse: true},
		handler: func(ctx context.Context, req interface{}) (interface{}, error) {
			ch := ctx.Value(constants.StreamingResponseChannelContextKey).(chan types.StreamChunk)
			ch <- types.StreamChunk{Data: []byte("hello " + ctx.Value(constants.AuthenticatedUser).(string))}
			return nil, nil
		},
	}
	stream := func(authorization string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/stream", nil)
		if authorization != "" {
			req.Header.Set("Authorization", authorization)
		}
		rec := httptest.NewRecorder()
		streamingDefaultHandler(req.Context(), rec, m.handler, m.decoder, m.encoder, req, m, s)
		return rec
	}

	if rec := stream(basicAuthHeader("ada", "secret")); rec.Code != http.StatusOK || rec.Body.String() != "hello ada" {
		t.Fatalf("valid credentials: expected the stream, got %d %q", rec.Code, rec.Body.String())
	}
	if rec := stream(""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("missing credentials: expected 401, got %d", rec.Code)
	}
	if rec := stream(basicAuthHeader("ada", "wrong")); rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong credentials: expected 401, got %d", rec.Code)
	}
}

func TestWebSocket_UpgradeIsGuardedAndMiddlewareRuns(t *testing.T) {
	s := &server{mux: mux.NewRouter()}
	s.Use(BasicAuth(map[string]string{"ada": "secret"}))

	handshakes := 0
	s.WebSocket("/ws").
		HandleHandshake(func(ctx context.Context, r *http.Request) (context.Context, error) {
			handshakes++
			return ctx, nil
		}).
		WithBeforeServe(func(ctx context.Context, msg interface{}) (context.Context, interface{}, error) {
			return ctx, append([]byte("in:"), msg.([]byte)...), nil
		}).
		WithAfterServe(func(ctx context.Context, msg interface{}) (interface{}, error) {
			return append(msg.([]byte), ":out"...), nil
		}).
		Serve(func(ctx context.Context) error {
			in := ctx.Value(constants.WebsocketRequestChannel).(chan types.WebsocketStreamChunk)
			out := ctx.Value(constants.WebsocketResponseChannel).(chan types.WebsocketStreamChunk)
			for chunk := range in {
				out <- types.WebsocketStreamChunk{Data: chunk.Data}
			}
			return nil
		})

	ts := httptest.NewServer(s.mux)
	defer ts.Close()
	url := "ws" + strings.TrimPrefix(ts.URL, "http") + "/ws"

	_, resp, err := gws.DefaultDialer.Dial(url, nil)
	if err == nil || resp == nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("upgrade without credentials: expected 401, got resp=%v err=%v", resp, err)
	}

	conn, _, err := gws.DefaultDialer.Dial(url, http.Header{"Authorization": {basicAuthHeader("ada", "secret")}})
	if err != nil {
		t.Fatalf("upgrade with credentials failed: %v", err)
	}
	defer conn.Close()
	if handshakes != 2 {
		t.Fatalf("expected the handshake hook on both upgrades, ran %d times", handshakes)
	}

	if err := conn.WriteMessage(gws.TextMessage, []byte("ping")); err != nil {
		t.Fatal(err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, reply, err := conn.ReadMessage()
	if err != nil || string(reply) != "in:ping:out" {
		t.Fatalf("expected middleware on both directions, got %q err=%v", reply, err)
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

func TestObservability_MetricsCountRequestsPerRoute(t *testing.T) {
	s := &server{}
	s.WithObservability(types.ObservabilityOptions{Metrics: true, Tracing: true, AccessLog: true})

	ok := &method{decoder: noBody, handler: okHandler}
	handler := s.instrument("GET", `/users/{id:[0-9]+}`, func(w http.ResponseWriter, r *http.Request) {
		httpDefaultHandler(r.Context(), w, ok.handler, ok.decoder, ok.encoder, r, ok, s)
	})
	failing := s.instrument("POST", "/orders", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	})

	for i := 0; i < 3; i++ {
		rec := httptest.NewRecorder()
		handler(rec, httptest.NewRequest(http.MethodGet, "/users/7", nil))
		if rec.Code != http.StatusOK || rec.Body.String() != "ok" {
			t.Fatalf("instrumented route must still answer, got %d %q", rec.Code, rec.Body.String())
		}
	}
	failing(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/orders", nil))

	rec := httptest.NewRecorder()
	s.handleMetrics(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	body := rec.Body.String()
	for _, want := range []string{
		`crazyhttp_requests_total{method="GET",route="/users/{id:[0-9]+}",code="200"} 3`,
		`crazyhttp_requests_total{method="POST",route="/orders",code="502"} 1`,
		`crazyhttp_request_duration_seconds_bucket{method="GET",route="/users/{id:[0-9]+}",le="0.005"} 3`,
		`crazyhttp_request_duration_seconds_bucket{method="GET",route="/users/{id:[0-9]+}",le="+Inf"} 3`,
		`crazyhttp_request_duration_seconds_count{method="GET",route="/users/{id:[0-9]+}"} 3`,
		`crazyhttp_requests_in_flight 0`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("metrics output is missing %q\n%s", want, body)
		}
	}
}

func TestObservability_OffLeavesHandlerUnwrapped(t *testing.T) {
	s := &server{}
	called := false
	handler := s.instrument("GET", "/test", func(w http.ResponseWriter, r *http.Request) {
		_, called = w.(*httptest.ResponseRecorder)
	})
	handler(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/test", nil))
	if !called {
		t.Fatal("with observability off the handler must receive the original writer")
	}
}

func TestHealth_DependencyChecks(t *testing.T) {
	s := &server{mux: mux.NewRouter(), routeMatchMap: make(map[string]map[constants.HttpMethodTypes]*method)}
	var cacheErr error
	s.AddHealthCheck("postgres", func(ctx context.Context) error { return nil })
	s.AddHealthCheck("cache", func(ctx context.Context) error { return cacheErr })
	s.registerHealth()

	health := func() *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		s.mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/health", nil))
		return rec
	}

	if rec := health(); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"cache":"ok"`) {
		t.Fatalf("all checks passing: expected 200, got %d %s", rec.Code, rec.Body.String())
	}

	cacheErr = context.DeadlineExceeded
	rec := health()
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("failing check: expected 503, got %d", rec.Code)
	}
	if body := rec.Body.String(); !strings.Contains(body, `"cache":"failed"`) || !strings.Contains(body, `"postgres":"ok"`) || strings.Contains(body, "deadline") {
		t.Fatalf("expected per-check status without the error text, got %s", body)
	}
}

func TestAdmin_LogLevelAndProfiles(t *testing.T) {
	level := new(slog.LevelVar)
	s := &server{}
	s.WithObservability(types.ObservabilityOptions{LogLevel: level})
	admin := s.adminHandler()

	call := func(method, target string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		admin.ServeHTTP(rec, httptest.NewRequest(method, target, nil))
		return rec
	}

	if rec := call(http.MethodPut, "/debug/loglevel?level=debug"); rec.Code != http.StatusOK || level.Level() != slog.LevelDebug {
		t.Fatalf("expected the level to change to debug, got %d and %v", rec.Code, level.Level())
	}
	if rec := call(http.MethodGet, "/debug/loglevel"); strings.TrimSpace(rec.Body.String()) != "DEBUG" {
		t.Fatalf("expected DEBUG, got %q", rec.Body.String())
	}
	if rec := call(http.MethodPut, "/debug/loglevel?level=loud"); rec.Code != http.StatusBadRequest || level.Level() != slog.LevelDebug {
		t.Fatalf("an unknown level must be refused and change nothing, got %d and %v", rec.Code, level.Level())
	}

	if rec := call(http.MethodGet, "/debug/pprof/goroutine?debug=1"); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "goroutine profile") {
		t.Fatalf("expected a goroutine profile, got %d", rec.Code)
	}
	if rec := call(http.MethodGet, "/debug/pprof/nope"); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown profile: expected 404, got %d", rec.Code)
	}
}

func TestMCP_ToolsResourcesAndPrompts(t *testing.T) {
	s := &server{}
	s.WithMCP(types.MCPOptions{Name: "orders", Version: "2.1.0"})
	s.MCPTool(types.MCPTool{
		Name:        "add",
		Description: "Add two numbers.",
		InputSchema: struct {
			A float64 `json:"a"`
			B float64 `json:"b"`
		}{},
	}, func(ctx context.Context, req interface{}) (interface{}, error) {
		args := req.(map[string]interface{})
		return map[string]float64{"sum": args["a"].(float64) + args["b"].(float64)}, nil
	})
	s.MCPTool(types.MCPTool{Name: "fail"}, func(ctx context.Context, req interface{}) (interface{}, error) {
		return nil, context.DeadlineExceeded
	})
	s.MCPResource(types.MCPResource{URI: "config://app", Name: "App config", MimeType: "text/plain"},
		func(ctx context.Context, req interface{}) (interface{}, error) { return "debug=false", nil })
	s.MCPPrompt(types.MCPPrompt{Name: "summarise", Arguments: []types.MCPPromptArgument{{Name: "topic", Required: true}}},
		func(ctx context.Context, req interface{}) (interface{}, error) {
			return "Summarise " + req.(map[string]interface{})["topic"].(string), nil
		})
	handler := s.mcpHandler()

	post := func(body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(body)))
		return rec
	}
	cases := []struct {
		name, body string
		want       []string
	}{
		{"initialize", `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26"}}`,
			[]string{`"protocolVersion":"2025-03-26"`, `"name":"orders"`, `"tools":{}`, `"resources":{}`, `"prompts":{}`}},
		{"unsupported version gets the newest", `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"1999-01-01"}}`,
			[]string{`"protocolVersion":"2025-06-18"`}},
		{"tools/list", `{"jsonrpc":"2.0","id":"a","method":"tools/list"}`,
			[]string{`"id":"a"`, `"name":"add"`, `"description":"Add two numbers."`, `"inputSchema":{`, `"required":["a","b"]`}},
		{"tools/call", `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"add","arguments":{"a":2,"b":3}}}`,
			[]string{`"text":"{\"sum\":5}"`}},
		{"failing tool is a result", `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"fail"}}`,
			[]string{`"isError":true`, `"result":`}},
		{"unknown tool", `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"nope"}}`,
			[]string{`"code":-32602`}},
		{"resources/read", `{"jsonrpc":"2.0","id":5,"method":"resources/read","params":{"uri":"config://app"}}`,
			[]string{`"text":"debug=false"`, `"mimeType":"text/plain"`}},
		{"prompts/get", `{"jsonrpc":"2.0","id":6,"method":"prompts/get","params":{"name":"summarise","arguments":{"topic":"QUIC"}}}`,
			[]string{`"role":"user"`, `"text":"Summarise QUIC"`}},
		{"prompt missing a required argument", `{"jsonrpc":"2.0","id":7,"method":"prompts/get","params":{"name":"summarise"}}`,
			[]string{`"code":-32602`}},
		{"unknown method", `{"jsonrpc":"2.0","id":8,"method":"sampling/createMessage"}`,
			[]string{`"code":-32601`}},
		{"malformed JSON", `{"jsonrpc":`, []string{`"code":-32700`, `"id":null`}},
	}
	for _, tc := range cases {
		body := post(tc.body).Body.String()
		for _, want := range tc.want {
			if !strings.Contains(body, want) {
				t.Errorf("%s: response is missing %s\n%s", tc.name, want, body)
			}
		}
	}

	if rec := post(`{"jsonrpc":"2.0","method":"notifications/initialized"}`); rec.Code != http.StatusAccepted || rec.Body.Len() != 0 {
		t.Fatalf("notification: expected an empty 202, got %d %q", rec.Code, rec.Body.String())
	}

	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/mcp", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET /mcp: expected 405, got %d", rec.Code)
	}
}

func TestMCP_OriginAndAuthGuards(t *testing.T) {
	s := &server{}
	s.WithMCP(types.MCPOptions{AllowedOrigins: []string{"https://console.example.com"}})
	s.Use(BasicAuth(map[string]string{"ada": "secret"}))
	handler := s.mcpHandler()

	post := func(origin, authorization string) int {
		req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		if authorization != "" {
			req.Header.Set("Authorization", authorization)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec.Code
	}
	auth := basicAuthHeader("ada", "secret")

	cases := []struct {
		name, origin, authorization string
		want                        int
	}{
		{"no origin, authenticated", "", auth, http.StatusOK},
		{"localhost origin", "http://localhost:3000", auth, http.StatusOK},
		{"listed origin", "https://console.example.com", auth, http.StatusOK},
		{"foreign origin", "https://evil.example.com", auth, http.StatusForbidden},
		{"lookalike of localhost", "http://localhost.evil.example.com", auth, http.StatusForbidden},
		{"no credentials", "", "", http.StatusUnauthorized},
	}
	for _, tc := range cases {
		if got := post(tc.origin, tc.authorization); got != tc.want {
			t.Errorf("%s: expected %d, got %d", tc.name, tc.want, got)
		}
	}
}

func BenchmarkHandler_NoTimeout(b *testing.B) {
	benchmarkHandler(b, 0)
}

func BenchmarkHandler_Timeout(b *testing.B) {
	benchmarkHandler(b, time.Second)
}

func benchmarkHandler(b *testing.B, timeout time.Duration) {
	m := &method{decoder: noBody, timeout: timeout, handler: okHandler}
	s := &server{}
	b.ReportAllocs()
	b.RunParallel(func(pb *testing.PB) {
		req := httptest.NewRequest(http.MethodGet, "/test", nil)
		for pb.Next() {
			httpDefaultHandler(req.Context(), httptest.NewRecorder(), m.handler, m.decoder, m.encoder, req, m, s)
		}
	})
}

func BenchmarkHandler_Observed(b *testing.B) {
	s := &server{}
	s.WithObservability(types.ObservabilityOptions{Metrics: true, Tracing: true})
	m := &method{decoder: noBody, handler: okHandler}
	handler := s.instrument("GET", "/test", func(w http.ResponseWriter, r *http.Request) {
		httpDefaultHandler(r.Context(), w, m.handler, m.decoder, m.encoder, r, m, s)
	})
	b.ReportAllocs()
	b.RunParallel(func(pb *testing.PB) {
		req := httptest.NewRequest(http.MethodGet, "/test", nil)
		for pb.Next() {
			handler(httptest.NewRecorder(), req)
		}
	})
}
