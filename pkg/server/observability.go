package server

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"runtime/pprof"
	"runtime/trace"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ayushanand18/crazyhttp/pkg/types"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	oteltrace "go.opentelemetry.io/otel/trace"
)

// This file holds everything the server can report about itself: per-route
// metrics, request tracing, access logs, dependency health checks, and the
// admin listener that serves metrics, profiles and the log level. All of it
// is opt-in, and a route that is not observed runs its handler directly.

// latencyBuckets are the upper bounds of the request duration histogram,
// the same as the Prometheus client default.
var latencyBuckets = [...]time.Duration{
	5 * time.Millisecond, 10 * time.Millisecond, 25 * time.Millisecond, 50 * time.Millisecond,
	100 * time.Millisecond, 250 * time.Millisecond, 500 * time.Millisecond,
	time.Second, 2500 * time.Millisecond, 5 * time.Second, 10 * time.Second,
}

// routeMetrics counts the requests of one route. Every field is fixed-size
// and atomic, so recording a request neither locks nor allocates.
type routeMetrics struct {
	labels  string                                 // method="GET",route="/users/{id}"
	codes   [500]atomic.Uint64                     // by status code, 100 to 599
	buckets [len(latencyBuckets) + 1]atomic.Uint64 // the last one is +Inf
	nanos   atomic.Uint64                          // total time spent
}

func (m *routeMetrics) record(status int, elapsed time.Duration) {
	if i := status - 100; i >= 0 && i < len(m.codes) {
		m.codes[i].Add(1)
	}
	bucket := 0
	for bucket < len(latencyBuckets) && elapsed > latencyBuckets[bucket] {
		bucket++
	}
	m.buckets[bucket].Add(1)
	m.nanos.Add(uint64(elapsed))
}

var labelEscaper = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`)

var recorders = sync.Pool{
	New: func() interface{} { return new(responseRecorder) },
}

// WithObservability turns on metrics, tracing and access logs for every
// HTTP route. Call it before ListenAndServe.
func (s *server) WithObservability(opts types.ObservabilityOptions) HttpServer {
	s.observability = opts
	return s
}

// instrument wraps a route's handler with whichever of metrics, tracing and
// access logging are enabled, and returns it untouched when none are.
func (s *server) instrument(httpMethod, pattern string, next http.HandlerFunc) http.HandlerFunc {
	opts := s.observability
	if !opts.Metrics && !opts.Tracing && !opts.AccessLog {
		return next
	}

	var stats *routeMetrics
	if opts.Metrics {
		stats = &routeMetrics{
			labels: `method="` + httpMethod + `",route="` + labelEscaper.Replace(pattern) + `"`,
		}
		s.metrics = append(s.metrics, stats)
	}

	// The tracer and propagator are the global ones, which forward to the
	// SDK whenever the application installs it, before or after this point.
	var tracer oteltrace.Tracer
	var propagator propagation.TextMapPropagator
	var spanOptions []oteltrace.SpanStartOption
	spanName := httpMethod + " " + pattern
	if opts.Tracing {
		tracer = otel.Tracer("github.com/ayushanand18/crazyhttp")
		propagator = otel.GetTextMapPropagator()
		spanOptions = []oteltrace.SpanStartOption{
			oteltrace.WithSpanKind(oteltrace.SpanKindServer),
			oteltrace.WithAttributes(
				attribute.String("http.request.method", httpMethod),
				attribute.String("http.route", pattern),
			),
		}
	}

	return func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()

		rec := recorders.Get().(*responseRecorder)
		rec.ResponseWriter, rec.status, rec.wrote, rec.bytes = w, http.StatusOK, false, 0

		var span oteltrace.Span
		if opts.Tracing {
			ctx := propagator.Extract(r.Context(), propagation.HeaderCarrier(r.Header))
			ctx, span = tracer.Start(ctx, spanName, spanOptions...)
			r = r.WithContext(ctx)
		}

		s.inFlight.Add(1)
		defer func() {
			s.inFlight.Add(-1)
			elapsed := time.Since(start)

			if stats != nil {
				stats.record(rec.status, elapsed)
			}
			if span != nil {
				if span.IsRecording() {
					span.SetAttributes(attribute.Int("http.response.status_code", rec.status))
					if rec.status >= http.StatusInternalServerError {
						span.SetStatus(codes.Error, http.StatusText(rec.status))
					}
				}
				span.End()
			}
			if opts.AccessLog {
				slog.LogAttrs(r.Context(), slog.LevelInfo, "request",
					slog.String("method", httpMethod),
					slog.String("route", pattern),
					slog.String("path", r.URL.Path),
					slog.Int("status", rec.status),
					slog.Duration("duration", elapsed),
					slog.Int("bytes", rec.bytes),
					slog.String("request_id", w.Header().Get("X-Request-ID")),
					slog.String("remote", r.RemoteAddr),
				)
			}

			rec.ResponseWriter = nil
			recorders.Put(rec)
		}()

		next(rec, r)
	}
}

// handleMetrics serves the collected metrics in the Prometheus text format.
func (s *server) handleMetrics(w http.ResponseWriter, r *http.Request) {
	buf := make([]byte, 0, 4096)

	buf = append(buf, "# HELP crazyhttp_requests_total Requests served, by route and status code.\n"...)
	buf = append(buf, "# TYPE crazyhttp_requests_total counter\n"...)
	for _, m := range s.metrics {
		for i := range m.codes {
			if n := m.codes[i].Load(); n > 0 {
				buf = append(buf, "crazyhttp_requests_total{"...)
				buf = append(buf, m.labels...)
				buf = append(buf, `,code="`...)
				buf = strconv.AppendInt(buf, int64(i+100), 10)
				buf = append(buf, `"} `...)
				buf = strconv.AppendUint(buf, n, 10)
				buf = append(buf, '\n')
			}
		}
	}

	buf = append(buf, "# HELP crazyhttp_request_duration_seconds Time from the first byte of a request to the end of its handler.\n"...)
	buf = append(buf, "# TYPE crazyhttp_request_duration_seconds histogram\n"...)
	for _, m := range s.metrics {
		// Prometheus buckets are cumulative; the stored ones are not.
		var count uint64
		for i := range m.buckets {
			count += m.buckets[i].Load()
			buf = append(buf, "crazyhttp_request_duration_seconds_bucket{"...)
			buf = append(buf, m.labels...)
			buf = append(buf, `,le="`...)
			if i < len(latencyBuckets) {
				buf = strconv.AppendFloat(buf, latencyBuckets[i].Seconds(), 'g', -1, 64)
			} else {
				buf = append(buf, "+Inf"...)
			}
			buf = append(buf, `"} `...)
			buf = strconv.AppendUint(buf, count, 10)
			buf = append(buf, '\n')
		}
		buf = append(buf, "crazyhttp_request_duration_seconds_sum{"...)
		buf = append(buf, m.labels...)
		buf = append(buf, "} "...)
		buf = strconv.AppendFloat(buf, time.Duration(m.nanos.Load()).Seconds(), 'g', -1, 64)
		buf = append(buf, "\ncrazyhttp_request_duration_seconds_count{"...)
		buf = append(buf, m.labels...)
		buf = append(buf, "} "...)
		buf = strconv.AppendUint(buf, count, 10)
		buf = append(buf, '\n')
	}

	buf = append(buf, "# HELP crazyhttp_requests_in_flight Requests currently being served.\n"...)
	buf = append(buf, "# TYPE crazyhttp_requests_in_flight gauge\n"...)
	buf = append(buf, "crazyhttp_requests_in_flight "...)
	buf = strconv.AppendInt(buf, s.inFlight.Load(), 10)
	buf = append(buf, '\n')

	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	_, _ = w.Write(buf)
}

type healthCheck struct {
	name  string
	check types.HealthCheckFunc
}

// AddHealthCheck makes GET /health depend on a dependency. Once any check
// is registered, /health runs them all on each call and answers 503 when
// one fails:
//
//	server.AddHealthCheck("postgres", func(ctx context.Context) error { return db.PingContext(ctx) })
func (s *server) AddHealthCheck(name string, check types.HealthCheckFunc) HttpServer {
	s.healthChecks = append(s.healthChecks, healthCheck{name: name, check: check})
	return s
}

// runHealthChecks reports each dependency as "ok" or "failed". The error
// itself goes to the log only, since /health is reachable by anyone.
func (s *server) runHealthChecks(w http.ResponseWriter, r *http.Request) {
	result := struct {
		Status string            `json:"status"`
		Checks map[string]string `json:"checks"`
	}{Status: "ok", Checks: make(map[string]string, len(s.healthChecks))}

	status := http.StatusOK
	for _, hc := range s.healthChecks {
		if err := hc.check(r.Context()); err != nil {
			slog.ErrorContext(r.Context(), "health check failed", "check", hc.name, "error", err)
			result.Checks[hc.name] = "failed"
			result.Status = "unavailable"
			status = http.StatusServiceUnavailable
			continue
		}
		result.Checks[hc.name] = "ok"
	}

	body, _ := json.Marshal(result)
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

// adminHandler serves the endpoints that expose internals. It is mounted on
// its own listener, never on the public ones.
//
// Profiles are written with runtime/pprof directly. Importing
// net/http/pprof would also register them on http.DefaultServeMux, and so
// expose them on any other server the application runs from that mux.
func (s *server) adminHandler() http.Handler {
	admin := http.NewServeMux()
	admin.HandleFunc("GET /metrics", s.handleMetrics)
	admin.HandleFunc("GET /debug/loglevel", s.handleLogLevel)
	admin.HandleFunc("PUT /debug/loglevel", s.handleLogLevel)
	admin.HandleFunc("GET /debug/pprof/profile", handleCPUProfile)
	admin.HandleFunc("GET /debug/pprof/trace", handleExecutionTrace)
	admin.HandleFunc("GET /debug/pprof/{profile}", handleProfile)
	return admin
}

// handleLogLevel reports the log level, and changes it on PUT:
//
//	curl -X PUT 'http://127.0.0.1:9090/debug/loglevel?level=debug'
func (s *server) handleLogLevel(w http.ResponseWriter, r *http.Request) {
	levelVar := s.observability.LogLevel

	if r.Method == http.MethodPut {
		var level slog.Level
		if err := level.UnmarshalText([]byte(r.URL.Query().Get("level"))); err != nil {
			http.Error(w, "level must be one of debug, info, warn, error", http.StatusBadRequest)
			return
		}
		if levelVar != nil {
			levelVar.Set(level)
		} else {
			slog.SetLogLoggerLevel(level)
		}
		slog.InfoContext(r.Context(), "log level changed", "level", level.String())
		_, _ = w.Write([]byte(level.String() + "\n"))
		return
	}

	if levelVar != nil {
		_, _ = w.Write([]byte(levelVar.Level().String() + "\n"))
		return
	}
	// slog does not expose the default handler's level, only whether a
	// given level is enabled, so the lowest enabled one is reported.
	for _, level := range []slog.Level{slog.LevelDebug, slog.LevelInfo, slog.LevelWarn, slog.LevelError} {
		if slog.Default().Enabled(r.Context(), level) {
			_, _ = w.Write([]byte(level.String() + "\n"))
			return
		}
	}
}

// handleProfile writes a named runtime profile (heap, goroutine, allocs,
// block, mutex, threadcreate) in the format `go tool pprof` reads. With
// ?debug=1 it is written as text instead.
func handleProfile(w http.ResponseWriter, r *http.Request) {
	profile := pprof.Lookup(r.PathValue("profile"))
	if profile == nil {
		http.Error(w, "unknown profile", http.StatusNotFound)
		return
	}
	debug, _ := strconv.Atoi(r.URL.Query().Get("debug"))
	if debug == 0 {
		w.Header().Set("Content-Type", "application/octet-stream")
	}
	_ = profile.WriteTo(w, debug)
}

// handleCPUProfile samples the CPU for ?seconds (30 by default).
func handleCPUProfile(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/octet-stream")
	if err := pprof.StartCPUProfile(w); err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	waitSeconds(r, 30)
	pprof.StopCPUProfile()
}

// handleExecutionTrace records an execution trace for ?seconds (1 by default).
func handleExecutionTrace(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/octet-stream")
	if err := trace.Start(w); err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	waitSeconds(r, 1)
	trace.Stop()
}

// waitSeconds blocks for the request's ?seconds, or until the client leaves.
func waitSeconds(r *http.Request, fallback int) {
	seconds, err := strconv.Atoi(r.URL.Query().Get("seconds"))
	if err != nil || seconds <= 0 {
		seconds = fallback
	}
	timer := time.NewTimer(time.Duration(seconds) * time.Second)
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-r.Context().Done():
	}
}
