package server

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"reflect"

	ashttp "github.com/ayushanand18/crazyhttp/internal/http"
	"github.com/ayushanand18/crazyhttp/internal/validate"
	"github.com/ayushanand18/crazyhttp/pkg/constants"
	"github.com/ayushanand18/crazyhttp/pkg/errors"
	"github.com/ayushanand18/crazyhttp/pkg/types"
	"github.com/gorilla/mux"
)

func httpDefaultHandler(
	ctx context.Context,
	w http.ResponseWriter,
	handler types.HandlerFunc,
	decoder types.HttpDecoder,
	encoder types.HttpEncoder,
	r *http.Request,
	m *method,
	s *server) {

	var response interface{}
	var request interface{}
	var err error

	defer func() {
		if r := recover(); r != nil {
			w.WriteHeader(http.StatusInternalServerError)
			slog.ErrorContext(ctx, "panic recovered in http handler", "panic:=", r)
			return
		}

		if err != nil {
			writeError(ctx, w, m, response, err)
		}
	}()

	ctx, err = defaultMiddleware(ctx, r)
	if err != nil {
		slog.ErrorContext(ctx, "error in default middlewares", "err:=", err)
		return
	}
	// The request ID is fixed for the whole request: handlers and custom
	// loggers read it from the context, clients from this header.
	if id, ok := ctx.Value(constants.RequestID).(string); ok && id != "" {
		w.Header().Set("X-Request-ID", id)
	}

	// CORS preflight is answered by the CORS policy alone; it never reaches
	// decoding or the handler.
	if s.cors != nil && ashttp.IsPreflightRequest(r) {
		if ashttp.IsOriginAllowed(r.Header.Get("Origin"), effectiveOrigins(m, s)) {
			headers := ashttp.PopulateCORSHeaders(r, nil, *s.cors)
			populateHeaders(headers, w)
		}
		w.WriteHeader(http.StatusNoContent)
		err = nil
		return
	}

	if !s.enforceCSRF(w, r) {
		w.WriteHeader(http.StatusForbidden)
		slog.ErrorContext(ctx, "csrf check failed")
		err = nil
		return
	}

	if len(m.options.AllowedOrigins) > 0 && !ashttp.IsOriginAllowed(r.Header.Get("Origin"), m.options.AllowedOrigins) {
		w.WriteHeader(http.StatusForbidden)
		slog.ErrorContext(ctx, "origin not allowed", "origin", r.Header.Get("Origin"))
		err = nil
		return
	}

	if decoder != nil {
		ctx, request, err = decoder(ctx, r)
		if err != nil {
			slog.ErrorContext(ctx, "error in decoding request", "err:=", err)
			if !errors.IsTyped(err) {
				err = errors.BadRequest.Wrap(err, "invalid request")
			}
			return
		}
	} else {
		ctx, request, err = ashttp.DefaultHttpDecode(ctx, r)
		if err != nil {
			slog.ErrorContext(ctx, "error in decoding request", "err:=", err)
			err = errors.BadRequest.Wrap(err, "malformed request body")
			return
		}
	}

	if m.options.ValidateRequest && m.inputSchema != nil {
		if !validateRequest(w, request, m.inputSchema) {
			err = nil
			return
		}
	}

	if m.rateLimiter != nil {
		key, ok := rateLimitKey(ctx, r, m.rateLimitContextKey)
		if !ok {
			w.WriteHeader(http.StatusInternalServerError)
			slog.ErrorContext(ctx, "rate limit key is not a string", "key:=", key)
			err = nil
			return
		}
		if !m.rateLimiter.Allow(key) {
			err = errors.TooManyRequests.New("rate limit exceeded")
			return
		}
	}

	// Server-wide middleware runs before route middleware, in registration
	// order. Any error stops the request and is mapped to a status code.
	for _, mw := range s.useMiddlewares {
		ctx, request, err = mw(ctx, request)
		if err != nil {
			return
		}
	}

	for _, mw := range m.beforeServeMiddlewares {
		ctx, request, err = mw(ctx, request)
		if err != nil {
			return
		}
	}

	handlerCtx := ctx
	if m.timeout > 0 {
		var cancel context.CancelFunc
		handlerCtx, cancel = context.WithTimeout(ctx, m.timeout)
		defer cancel()
	}
	if m.timeout > 0 {
		response, err = runWithDeadline(handlerCtx, handler, request)
	} else {
		response, err = handler(handlerCtx, request)
	}
	if m.timeout > 0 && ctx.Err() == nil && handlerCtx.Err() == context.DeadlineExceeded {
		response = nil
		err = errors.GatewayTimeout.New("endpoint timeout")
	}
	if err != nil {
		return
	}

	for _, mw := range m.afterServeMiddlewares {
		response, err = mw(ctx, response)
		if err != nil {
			return
		}
	}

	for _, mw := range s.useResponseMiddlewares {
		response, err = mw(ctx, response)
		if err != nil {
			return
		}
	}

	var headers map[string][]string
	var body []byte
	if encoder != nil {
		headers, body, err = encoder(ctx, response, err)
		if err != nil {
			slog.ErrorContext(ctx, "error in encoding response", "err:=", err)
			return
		}
	} else {
		headers, body, err = ashttp.DefaultHttpEncode(ctx, response)
		if err != nil {
			slog.ErrorContext(ctx, "error in default encoding response", "err:=", err)
			return
		}
	}

	headers = ashttp.PopulateDefaultServerHeaders(ctx, r, headers)
	if s.cors != nil && ashttp.IsOriginAllowed(r.Header.Get("Origin"), effectiveOrigins(m, s)) {
		headers = ashttp.PopulateCORSHeaders(r, headers, *s.cors)
	}

	populateHeaders(headers, w)

	populateBody(w, body)
}

// writeError maps err to its HTTP status and writes it. The route's error
// encoder, when set, supplies the headers and body.
func writeError(ctx context.Context, w http.ResponseWriter, m *method, response interface{}, err error) {
	var headers map[string][]string
	var body []byte

	if m.errorEncoder != nil {
		var encodeErr error
		headers, body, encodeErr = m.errorEncoder(ctx, response, err)
		if encodeErr != nil {
			w.WriteHeader(http.StatusInternalServerError)
			slog.ErrorContext(ctx, "error in encoding error response", "err:=", encodeErr)
			return
		}
	}

	populateHeaders(headers, w)
	w.WriteHeader(errors.DecodeErrorToHttpErrorStatus(err))
	populateBody(w, body)
}

// preflightHandler answers CORS preflight for one path. The route the
// browser is about to call is named by Access-Control-Request-Method, and
// that route's origin rules decide whether the CORS headers are sent.
func (s *server) preflightHandler(methods map[constants.HttpMethodTypes]*method) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !ashttp.IsPreflightRequest(r) {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		m, ok := methods[constants.HttpMethodTypes(r.Header.Get("Access-Control-Request-Method"))]
		if ok && ashttp.IsOriginAllowed(r.Header.Get("Origin"), effectiveOrigins(m, s)) {
			populateHeaders(ashttp.PopulateCORSHeaders(r, nil, *s.cors), w)
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// effectiveOrigins resolves which origin patterns govern a route: the
// route's own AllowedOrigins when set, otherwise the server CORS policy.
func effectiveOrigins(m *method, s *server) []string {
	if len(m.options.AllowedOrigins) > 0 {
		return m.options.AllowedOrigins
	}
	if s.cors != nil {
		return s.cors.AllowedOrigins
	}
	return nil
}

// rateLimitKey resolves the bucket key for a request: the configured
// context key first, then the shared rate-limit key, then the client IP.
func rateLimitKey(ctx context.Context, r *http.Request, contextKey string) (string, bool) {
	var key interface{}
	if contextKey != "" {
		key = ctx.Value(constants.ContextKeys(contextKey))
	}
	if key == nil || key == "" {
		key = ctx.Value(constants.RateLimitCustomKey)
	}
	if key == nil || key == "" {
		key = remoteHost(r.RemoteAddr)
	}
	resolved, ok := key.(string)
	return resolved, ok
}

// validateRequest decodes the generic request into a fresh value of the
// input schema's type and checks its `validate` tags. On failure it writes
// the 422 response itself and reports false.
func validateRequest(w http.ResponseWriter, request interface{}, schema interface{}) bool {
	target, err := decodeIntoSchema(request, schema)
	if err != nil {
		writeValidationError(w, map[string]string{"body": "invalid"})
		return false
	}

	failures, err := validate.Validate(target)
	if err != nil || len(failures) == 0 {
		return err == nil
	}

	writeValidationError(w, failures)
	return false
}

// decodeIntoSchema round-trips the generic decoded request through JSON
// into a fresh value of the schema type, ready for validation.
func decodeIntoSchema(request interface{}, schema interface{}) (interface{}, error) {
	schemaType := reflect.TypeOf(schema)
	for schemaType != nil && schemaType.Kind() == reflect.Pointer {
		schemaType = schemaType.Elem()
	}
	if schemaType == nil || schemaType.Kind() != reflect.Struct {
		// Only struct schemas can be validated; anything else passes.
		return request, nil
	}

	target := reflect.New(schemaType).Interface()
	raw, err := json.Marshal(request)
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(raw, target); err != nil {
		return nil, err
	}
	return target, nil
}

func writeValidationError(w http.ResponseWriter, fields map[string]string) {
	body, _ := json.Marshal(map[string]interface{}{
		"error":  "validation_failed",
		"fields": fields,
	})
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(422) // errors.UnprocessableEntity
	_, _ = w.Write(body)
}

func defaultMiddleware(ctx context.Context, r *http.Request) (outgoingContext context.Context, err error) {
	ctx = context.WithValue(ctx, constants.HttpRequestHeaders, r.Header)
	ctx = context.WithValue(ctx, constants.RequestID, requestIDFor(r))

	params := make(map[string]string)
	for key, values := range r.URL.Query() {
		if len(values) > 0 {
			params[key] = values[0]
		}
	}

	ctx = context.WithValue(ctx, constants.HttpRequestURLParams, params)

	ctx = context.WithValue(ctx, constants.HttpRequestPathValues, mux.Vars(r))

	return ctx, nil
}
