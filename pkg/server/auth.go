package server

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/ayushanand18/crazyhttp/pkg/constants"
	"github.com/ayushanand18/crazyhttp/pkg/errors"
	"github.com/ayushanand18/crazyhttp/pkg/types"
)

// This file provides authentication as ordinary request middleware, so it
// composes with everything else in the library: attach it to one route with
// WithBeforeServe, or to the whole server with Use. Failures return the
// typed Unauthorized error, which the handler maps to 401. On success the
// identity is stored in the context under constants.AuthenticatedUser (and
// JWT claims under constants.AuthClaims) for handlers and later middleware.

// BasicAuth returns middleware that checks HTTP Basic credentials against a
// fixed username/password set. For anything dynamic (a database, an IdP),
// use BasicAuthFunc instead.
func BasicAuth(credentials map[string]string) types.HttpRequestMiddleware {
	return BasicAuthFunc(func(username, password string) bool {
		expected, ok := credentials[username]
		if !ok {
			return false
		}
		return subtle.ConstantTimeCompare([]byte(password), []byte(expected)) == 1
	})
}

// BasicAuthFunc is BasicAuth with a caller-supplied credential check, so the
// verification can hit any user store without changing the middleware.
func BasicAuthFunc(verify func(username, password string) bool) types.HttpRequestMiddleware {
	return func(ctx context.Context, request interface{}) (context.Context, interface{}, error) {
		headers, _ := ctx.Value(constants.HttpRequestHeaders).(http.Header)
		username, password, ok := parseBasicAuth(headers.Get("Authorization"))
		if !ok || verify == nil || !verify(username, password) {
			return ctx, request, errors.Unauthorized.New("invalid credentials")
		}
		ctx = context.WithValue(ctx, constants.AuthenticatedUser, username)
		return ctx, request, nil
	}
}

// JWTAuth returns middleware that verifies an HS256 Bearer token with the
// given secret and exposes its claims to the handler. For other signing
// methods or key sources, use JWTAuthFunc with your own verifier.
func JWTAuth(secret []byte) types.HttpRequestMiddleware {
	return JWTAuthFunc(func(_ context.Context, token string) (map[string]interface{}, error) {
		return verifyHS256(token, secret)
	})
}

// JWTAuthFunc is JWTAuth with a caller-supplied verifier. The verifier
// receives the raw token and returns its claims; returning an error (or nil
// claims) rejects the request with 401.
func JWTAuthFunc(verify func(ctx context.Context, token string) (map[string]interface{}, error)) types.HttpRequestMiddleware {
	return func(ctx context.Context, request interface{}) (context.Context, interface{}, error) {
		headers, _ := ctx.Value(constants.HttpRequestHeaders).(http.Header)
		token, ok := strings.CutPrefix(headers.Get("Authorization"), "Bearer ")
		if !ok || token == "" || verify == nil {
			return ctx, request, errors.Unauthorized.New("missing bearer token")
		}

		claims, err := verify(ctx, token)
		if err != nil || claims == nil {
			return ctx, request, errors.Unauthorized.New("invalid token")
		}
		if err := checkTokenTimes(claims); err != nil {
			return ctx, request, err
		}

		ctx = context.WithValue(ctx, constants.AuthClaims, claims)
		if sub, ok := claims["sub"].(string); ok && sub != "" {
			ctx = context.WithValue(ctx, constants.AuthenticatedUser, sub)
		}
		return ctx, request, nil
	}
}

func parseBasicAuth(header string) (username, password string, ok bool) {
	encoded, found := strings.CutPrefix(header, "Basic ")
	if !found {
		return "", "", false
	}
	decoded, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return "", "", false
	}
	username, password, found = strings.Cut(string(decoded), ":")
	return username, password, found
}

// verifyHS256 checks an HMAC-SHA256 signature and returns the payload claims.
func verifyHS256(token string, secret []byte) (map[string]interface{}, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil, errors.Unauthorized.New("malformed token")
	}

	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(parts[0] + "." + parts[1]))
	expected := mac.Sum(nil)

	signature, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || !hmac.Equal(signature, expected) {
		return nil, errors.Unauthorized.New("invalid token signature")
	}

	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil, errors.Unauthorized.New("malformed token payload")
	}

	var claims map[string]interface{}
	if err := json.Unmarshal(payload, &claims); err != nil {
		return nil, errors.Unauthorized.New("malformed token claims")
	}
	return claims, nil
}

func checkTokenTimes(claims map[string]interface{}) error {
	now := time.Now().Unix()
	if exp, ok := claims["exp"].(float64); ok && now >= int64(exp) {
		return errors.Unauthorized.New("token expired")
	}
	if nbf, ok := claims["nbf"].(float64); ok && now < int64(nbf) {
		return errors.Unauthorized.New("token not yet valid")
	}
	return nil
}
