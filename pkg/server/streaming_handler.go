package server

import (
	"context"
	"log/slog"
	"net/http"
	"sync"

	ashttp "github.com/ayushanand18/crazyhttp/internal/http"
	"github.com/ayushanand18/crazyhttp/internal/validate"
	"github.com/ayushanand18/crazyhttp/pkg/constants"
	"github.com/ayushanand18/crazyhttp/pkg/errors"
	"github.com/ayushanand18/crazyhttp/pkg/types"
)

func streamingDefaultHandler(
	ctx context.Context,
	w http.ResponseWriter,
	handler types.HandlerFunc,
	decoder types.HttpDecoder,
	encoder types.HttpEncoder,
	r *http.Request,
	m *method,
	s *server,
) {
	ctx = context.WithValue(ctx, constants.RequestID, requestIDFor(r))
	w.Header().Set("X-Request-ID", ctx.Value(constants.RequestID).(string))

	if len(m.options.AllowedOrigins) > 0 &&
		!ashttp.IsOriginAllowed(r.Header.Get("Origin"), m.options.AllowedOrigins) {
		w.WriteHeader(http.StatusForbidden)
		slog.ErrorContext(ctx, "origin not allowed", "origin", r.Header.Get("Origin"))
		return
	}

	if !s.enforceCSRF(w, r) {
		w.WriteHeader(http.StatusForbidden)
		slog.ErrorContext(ctx, "csrf check failed")
		return
	}

	// The allowance is checked before the 200 is written, so an over-limit
	// client still gets a real 429 instead of an empty stream.
	if m.rateLimiter != nil {
		key, ok := rateLimitKey(ctx, r, m.rateLimitContextKey)
		if !ok {
			w.WriteHeader(http.StatusInternalServerError)
			slog.ErrorContext(ctx, "rate limit key is not a string")
			return
		}
		if !m.rateLimiter.Allow(key) {
			w.WriteHeader(errors.DecodeErrorToHttpErrorStatus(errors.TooManyRequests.New("rate limit exceeded")))
			return
		}
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	if s.cors != nil && ashttp.IsOriginAllowed(r.Header.Get("Origin"), effectiveOrigins(m, s)) {
		for key, values := range ashttp.PopulateCORSHeaders(r, nil, *s.cors) {
			for _, v := range values {
				w.Header().Add(key, v)
			}
		}
	}

	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "Streaming unsupported by this server!", http.StatusInternalServerError)
		return
	}

	w.WriteHeader(http.StatusOK)

	// master cancel context
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	ch := make(chan types.StreamChunk)

	// safe channel close
	var once sync.Once
	closeAll := func() {
		once.Do(func() { close(ch) })
	}

	// expose channel in ctx
	ctx = context.WithValue(ctx, constants.StreamingResponseChannelContextKey, ch)

	// worker goroutine: decode, validate, middleware, call handler
	go func() {
		defer func() {
			cancel()
			closeAll()
		}()

		var request interface{}
		var err error

		if decoder != nil {
			ctx, request, err = decoder(ctx, r)
			if err != nil {
				slog.ErrorContext(ctx, "decode error", "error", err)
				return
			}
		}

		if m.options.ValidateRequest && m.inputSchema != nil && request != nil {
			target, derr := decodeIntoSchema(request, m.inputSchema)
			if derr != nil {
				slog.ErrorContext(ctx, "validation decode error", "error", derr)
				return
			}
			failures, verr := validate.Validate(target)
			if verr != nil || len(failures) > 0 {
				slog.ErrorContext(ctx, "validation failed", "fields", failures)
				return
			}
		}

		for _, mw := range s.useMiddlewares {
			ctx, request, err = mw(ctx, request)
			if err != nil {
				slog.ErrorContext(ctx, "server middleware error", "error", err)
				return
			}
		}
		for _, mw := range m.beforeServeMiddlewares {
			ctx, request, err = mw(ctx, request)
			if err != nil {
				slog.ErrorContext(ctx, "middleware error", "error", err)
				return
			}
		}

		_, err = handler(ctx, request)
		if err != nil {
			slog.ErrorContext(ctx, "handler error", "error", err)
			return
		}
	}()

	// writer loop (main goroutine)
	for {
		select {
		case chunk, ok := <-ch:
			if !ok {
				return
			}

			var headers map[string][]string
			var encoded []byte
			var err error

			if encoder != nil {
				headers, encoded, err = encoder(ctx, chunk.Data, nil)
			} else {
				headers, encoded, err = ashttp.DefaultHttpEncode(ctx, chunk.Data)
			}
			if err != nil {
				slog.ErrorContext(ctx, "encode error", "error", err)
				cancel()
				return
			}

			for key, value := range headers {
				w.Header().Del(key)
				for _, v := range value {
					w.Header().Add(key, v)
				}
			}

			if _, err := w.Write(encoded); err != nil {
				cancel()
				return
			}

			flusher.Flush()

		case <-ctx.Done():
			closeAll()
			return
		}
	}
}
