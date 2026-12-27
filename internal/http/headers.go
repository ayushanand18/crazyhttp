package http

import (
	"context"
	"net/http"
	"strconv"
	"strings"

	"github.com/ayushanand18/crazyhttp/pkg/types"
)

// PopulateDefaultServerHeaders adds the headers every response carries.
// CORS is deliberately not handled here anymore: it is only emitted when a
// CORS policy is configured, via PopulateCORSHeaders.
func PopulateDefaultServerHeaders(ctx context.Context, r *http.Request, headers map[string][]string) map[string][]string {
	if headers == nil {
		headers = make(map[string][]string)
	}

	headers["X-Server"] = []string{"crazyhttp"}

	return headers
}

// PopulateCORSHeaders adds CORS headers for an allowed origin. Callers must
// only invoke it after the origin has passed IsOriginAllowed; an origin that
// arrives without an Origin header gets no CORS headers at all.
func PopulateCORSHeaders(r *http.Request, headers map[string][]string, opts types.CORSOptions) map[string][]string {
	if headers == nil {
		headers = make(map[string][]string)
	}

	origin := r.Header.Get("Origin")
	if origin == "" {
		return headers
	}

	headers["Access-Control-Allow-Origin"] = []string{origin}
	if len(opts.AllowedMethods) > 0 {
		headers["Access-Control-Allow-Methods"] = []string{strings.Join(opts.AllowedMethods, ", ")}
	}
	if len(opts.AllowedHeaders) > 0 {
		headers["Access-Control-Allow-Headers"] = []string{strings.Join(opts.AllowedHeaders, ", ")}
	}
	if opts.AllowCredentials {
		headers["Access-Control-Allow-Credentials"] = []string{"true"}
	}
	if opts.MaxAgeSeconds > 0 {
		headers["Access-Control-Max-Age"] = []string{strconv.Itoa(opts.MaxAgeSeconds)}
	}

	return headers
}

// IsPreflightRequest reports whether r is a CORS preflight request.
func IsPreflightRequest(r *http.Request) bool {
	return r.Method == http.MethodOptions &&
		r.Header.Get("Origin") != "" &&
		r.Header.Get("Access-Control-Request-Method") != ""
}
