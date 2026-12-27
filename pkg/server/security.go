package server

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"net/http"

	"github.com/ayushanand18/crazyhttp/pkg/types"
)

// newRandomToken returns a hex-encoded random token of n bytes.
func newRandomToken(n int) string {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return ""
	}
	return hex.EncodeToString(buf)
}

// requestIDFor returns the incoming X-Request-ID when the client supplied
// one, and a fresh random ID otherwise.
func requestIDFor(r *http.Request) string {
	if id := r.Header.Get("X-Request-ID"); id != "" {
		return id
	}
	return newRandomToken(16)
}

func csrfCookieName(opts *types.CSRFOptions) string {
	if opts.CookieName != "" {
		return opts.CookieName
	}
	return "csrf_token"
}

func csrfHeaderName(opts *types.CSRFOptions) string {
	if opts.HeaderName != "" {
		return opts.HeaderName
	}
	return "X-CSRF-Token"
}

// enforceCSRF applies the double-submit-cookie check for one request. Safe
// methods pass and receive the token cookie when it is missing, so a client
// can read it and echo it back; unsafe methods must present a header equal
// to the cookie. It reports whether the request may continue.
func (s *server) enforceCSRF(w http.ResponseWriter, r *http.Request) bool {
	if s.csrf == nil {
		return true
	}

	cookieName := csrfCookieName(s.csrf)
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		if _, err := r.Cookie(cookieName); err != nil {
			http.SetCookie(w, &http.Cookie{
				Name:     cookieName,
				Value:    newRandomToken(32),
				Path:     "/",
				SameSite: http.SameSiteLaxMode,
				Secure:   s.csrf.Secure,
			})
		}
		return true
	default:
		cookie, err := r.Cookie(cookieName)
		if err != nil || cookie.Value == "" {
			return false
		}
		header := r.Header.Get(csrfHeaderName(s.csrf))
		return subtle.ConstantTimeCompare([]byte(header), []byte(cookie.Value)) == 1
	}
}
