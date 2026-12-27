package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httputil"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ayushanand18/crazyhttp/internal/config"
	internalhttp "github.com/ayushanand18/crazyhttp/internal/http"
	"github.com/ayushanand18/crazyhttp/pkg/errors"
	"github.com/ayushanand18/crazyhttp/pkg/types"
	gws "github.com/gorilla/websocket"
)

func checkIfTlsCertificateIsMissing(ctx context.Context) bool {
	keyRawBytes := config.GetBytes(ctx, "service.tls.key.raw")
	if len(keyRawBytes) > 0 {
		return false
	}

	certRawBytes := config.GetBytes(ctx, "service.tls.certificate.raw")
	if len(certRawBytes) > 0 {
		return false
	}

	var keyFile, certFile string

	keyFile = config.GetString(ctx, "service.tls.key.path", "key.pem")
	certFile = config.GetString(ctx, "service.tls.certificate.path", "cert.pem")

	_, certErr := os.Stat(certFile)
	_, keyErr := os.Stat(keyFile)

	if os.IsNotExist(certErr) || os.IsNotExist(keyErr) {
		return true
	}

	return false
}

func resolveTimeout(ctx context.Context, path string) time.Duration {
	seconds := config.GetInt(ctx, "service.timeout.default_seconds", 0)
	if endpoints, ok := config.GetValue(ctx, "service.timeout.endpoints").(map[string]interface{}); ok {
		if v, ok := endpoints[path]; ok {
			switch n := v.(type) {
			case int:
				seconds = n
			case int64:
				seconds = int(n)
			case float64:
				seconds = int(n)
			}
		}
	}
	if seconds <= 0 {
		return 0
	}
	return time.Duration(seconds) * time.Second
}

// remoteHost strips the port from a "host:port" or "[v6]:port" address
// without allocating.
func remoteHost(addr string) string {
	if i := strings.LastIndexByte(addr, ':'); i >= 0 {
		addr = addr[:i]
	}
	return strings.TrimSuffix(strings.TrimPrefix(addr, "["), "]")
}

// altSvcHandler advertises the HTTP/3 endpoint on every TCP response so
// clients can discover it. The header value is built once and shared.
func altSvcHandler(next http.Handler, h3Addr string) http.Handler {
	altSvc := []string{`h3="` + h3Addr[strings.LastIndexByte(h3Addr, ':'):] + `"; ma=2592000`}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header()["Alt-Svc"] = altSvc
		next.ServeHTTP(w, r)
	})
}

const (
	jobRunning int32 = iota
	jobFinished
	jobAbandoned
)

// handlerJob carries one handler call to its goroutine and the result back.
// Whoever moves state off jobRunning first owns the outcome: the handler's
// goroutine by finishing, or the waiter by giving up at the deadline.
type handlerJob struct {
	ctx      context.Context
	handler  types.HandlerFunc
	request  interface{}
	response interface{}
	err      error
	state    atomic.Int32
	done     chan struct{}
}

var handlerJobs = sync.Pool{
	New: func() interface{} { return &handlerJob{done: make(chan struct{}, 1)} },
}

func runHandlerJob(j *handlerJob) {
	defer func() {
		if rec := recover(); rec != nil {
			slog.ErrorContext(j.ctx, "panic recovered in http handler", "panic:=", rec)
			j.response, j.err = nil, errors.InternalServerError.New("handler panicked")
		}
		if j.state.CompareAndSwap(jobRunning, jobFinished) {
			j.done <- struct{}{}
			return
		}
		// The waiter already answered 504 and left; nobody reads the result.
		j.release()
	}()
	j.response, j.err = j.handler(j.ctx, j.request)
}

func (j *handlerJob) release() {
	j.ctx, j.handler, j.request, j.response, j.err = nil, nil, nil, nil, nil
	j.state.Store(jobRunning)
	handlerJobs.Put(j)
}

// runWithDeadline calls handler on its own goroutine and waits for it until
// ctx is done, so the server can answer at the deadline even when a handler
// ignores its context. On expiry it returns ctx.Err() immediately and the
// handler's eventual result is discarded.
//
// A goroutine per call measured faster than handing calls to a shared pool
// of workers: the runtime recycles goroutines per core, while a pool
// funnels every call through one contended channel.
func runWithDeadline(ctx context.Context, handler types.HandlerFunc, request interface{}) (interface{}, error) {
	job := handlerJobs.Get().(*handlerJob)
	job.ctx, job.handler, job.request = ctx, handler, request

	go runHandlerJob(job)

	select {
	case <-job.done:
	case <-ctx.Done():
		if job.state.CompareAndSwap(jobRunning, jobAbandoned) {
			return nil, ctx.Err()
		}
		// The handler finished in the same instant; take its result.
		<-job.done
	}

	response, err := job.response, job.err
	job.release()
	return response, err
}

func injectConstantHeaders() map[string]string {
	defaultHeaders := make(map[string]string)
	defaultHeaders["X-Server"] = "crazyhttp"

	return defaultHeaders
}

func CastParams(in interface{}, out interface{}) (interface{}, error) {
	b, err := json.Marshal(in)
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, out); err != nil {
		return nil, err
	}
	return out, nil
}

// DumpRequest prints the full HTTP request (headers + body if present)
func DumpRequest(req *http.Request) {
	// Read and restore the body so it can be read again
	var bodyBytes []byte
	if req.Body != nil {
		bodyBytes, _ = io.ReadAll(req.Body)
		req.Body = io.NopCloser(bytes.NewBuffer(bodyBytes)) // Restore body
	}

	// Dump the full request (headers + body)
	dump, err := httputil.DumpRequest(req, true)
	if err != nil {
		slog.Error("Failed to dump HTTP request", "error", err)
		return
	}

	slog.Info("HTTP Request Dump", "method", req.Method, "url", req.URL.String(), "request", string(dump))

	// Restore the body again to ensure downstream handlers can read it
	req.Body = io.NopCloser(bytes.NewBuffer(bodyBytes))
}

// GetWebSocketHandlerFunc wraps a method onto websocket handler func
func (ws *websocket) GetWebSocketHandlerFunc(handler types.WebsocketHandlerFunc) func(w http.ResponseWriter, r *http.Request) {
	return func(w http.ResponseWriter, r *http.Request) {
		// The upgrade is an ordinary HTTP request, so it passes the handshake
		// hook and the server-wide middleware before a socket is opened.
		ctx, err := defaultMiddleware(r.Context(), r)
		if err == nil && ws.handshake != nil {
			ctx, err = ws.handshake(ctx, r)
		}
		for i := 0; err == nil && i < len(ws.s.useMiddlewares); i++ {
			ctx, _, err = ws.s.useMiddlewares[i](ctx, nil)
		}
		if err != nil {
			w.WriteHeader(errors.DecodeErrorToHttpErrorStatus(err))
			return
		}

		upgrader := gws.Upgrader{
			CheckOrigin: func(req *http.Request) bool {
				if len(ws.options.AllowedOrigins) > 0 &&
					!internalhttp.IsOriginAllowed(r.Header.Get("Origin"), ws.options.AllowedOrigins) {
					return false
				}
				return true
			},
		}

		c, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			slog.Error("Error handling Upgrading websocket", "error", err)
			return
		}
		defer c.Close()

		websocketHandler(ctx, c, w, r, ws, handler)
	}
}

func populateHeaders(headers map[string][]string, w http.ResponseWriter) {
	for key, value := range headers {
		w.Header().Del(key)
		for _, v := range value {
			w.Header().Add(key, v)
		}
	}
}

func populateBody(w http.ResponseWriter, body []byte) {
	if body != nil {
		_, err := w.Write(body)
		if err != nil {
			panic(err)
		}
	}
}
