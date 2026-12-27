package server

import (
	"context"
	"crypto"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"math/big"
	"net/http"
	"strings"
	"sync"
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

// APIKeyAuth returns middleware that accepts a fixed set of API keys sent in
// the given header. keys maps each key to the identity it authenticates as.
// For keys held in a store, use APIKeyAuthFunc instead.
func APIKeyAuth(header string, keys map[string]string) types.HttpRequestMiddleware {
	// Keys are indexed by digest so a lookup never compares secret bytes
	// against the presented key.
	identities := make(map[[sha256.Size]byte]string, len(keys))
	for key, identity := range keys {
		identities[sha256.Sum256([]byte(key))] = identity
	}
	return APIKeyAuthFunc(header, func(_ context.Context, key string) (string, bool) {
		identity, ok := identities[sha256.Sum256([]byte(key))]
		return identity, ok
	})
}

// APIKeyAuthFunc is APIKeyAuth with a caller-supplied lookup. The lookup
// receives the presented key and returns the identity it belongs to.
func APIKeyAuthFunc(header string, verify func(ctx context.Context, key string) (identity string, ok bool)) types.HttpRequestMiddleware {
	return func(ctx context.Context, request interface{}) (context.Context, interface{}, error) {
		headers, _ := ctx.Value(constants.HttpRequestHeaders).(http.Header)
		key := headers.Get(header)
		if key == "" || verify == nil {
			return ctx, request, errors.Unauthorized.New("missing api key")
		}
		identity, ok := verify(ctx, key)
		if !ok {
			return ctx, request, errors.Unauthorized.New("invalid api key")
		}
		ctx = context.WithValue(ctx, constants.AuthenticatedUser, identity)
		return ctx, request, nil
	}
}

// OAuthJWKS returns middleware that verifies RS256 and ES256 Bearer tokens
// against the signing keys an identity provider publishes at a JWKS URL,
// and checks the issuer and audience when they are configured. Keys are
// fetched on first use and cached; no background goroutine is started.
func OAuthJWKS(opts types.OAuthOptions) types.HttpRequestMiddleware {
	keys := &jwksCache{
		url:     opts.JWKSURL,
		client:  opts.HTTPClient,
		refresh: time.Duration(opts.RefreshIntervalSeconds) * time.Second,
	}
	if keys.client == nil {
		keys.client = &http.Client{Timeout: 10 * time.Second}
	}
	if keys.refresh <= 0 {
		keys.refresh = time.Hour
	}

	return JWTAuthFunc(func(ctx context.Context, token string) (map[string]interface{}, error) {
		claims, err := keys.verify(ctx, token)
		if err != nil {
			return nil, err
		}
		if opts.Issuer != "" && claims["iss"] != opts.Issuer {
			return nil, errors.Unauthorized.New("unexpected token issuer")
		}
		if opts.Audience != "" && !claimContains(claims["aud"], opts.Audience) {
			return nil, errors.Unauthorized.New("unexpected token audience")
		}
		return claims, nil
	})
}

// RequireRoles returns middleware that lets a request through only when the
// authenticated caller holds at least one of the given roles. It must run
// after an auth middleware. The caller's roles are read from
// constants.AuthRoles when an earlier middleware stored a []string there,
// and otherwise from the token's "roles" claim or space-separated "scope"
// claim. An unauthenticated request gets 401, a missing role 403.
func RequireRoles(roles ...string) types.HttpRequestMiddleware {
	return func(ctx context.Context, request interface{}) (context.Context, interface{}, error) {
		if ctx.Value(constants.AuthenticatedUser) == nil && ctx.Value(constants.AuthClaims) == nil {
			return ctx, request, errors.Unauthorized.New("authentication required")
		}
		for _, role := range roles {
			if hasRole(ctx, role) {
				return ctx, request, nil
			}
		}
		return ctx, request, errors.Forbidden.New("insufficient role")
	}
}

func hasRole(ctx context.Context, role string) bool {
	if granted, ok := ctx.Value(constants.AuthRoles).([]string); ok {
		for _, r := range granted {
			if r == role {
				return true
			}
		}
		return false
	}

	claims, _ := ctx.Value(constants.AuthClaims).(map[string]interface{})
	if claimContains(claims["roles"], role) {
		return true
	}
	scope, _ := claims["scope"].(string)
	for scope != "" {
		var granted string
		granted, scope, _ = strings.Cut(scope, " ")
		if granted == role {
			return true
		}
	}
	return false
}

// claimContains reports whether a claim that may be a single string or an
// array of strings (as "aud" and "roles" are) includes want.
func claimContains(claim interface{}, want string) bool {
	switch v := claim.(type) {
	case string:
		return v == want
	case []interface{}:
		for _, item := range v {
			if item == want {
				return true
			}
		}
	}
	return false
}

// jwksMinRefetch is the shortest gap between two fetches of a key set. It
// keeps tokens with forged key IDs from flooding the identity provider and
// paces retries while the provider is unreachable.
const jwksMinRefetch = time.Minute

// jwksCache holds an identity provider's signing keys by key ID.
type jwksCache struct {
	url     string
	client  *http.Client
	refresh time.Duration

	mu          sync.RWMutex
	keys        map[string]crypto.PublicKey
	fetchedAt   time.Time // last successful fetch
	attemptedAt time.Time // last fetch, successful or not
}

type jwk struct {
	Kty string `json:"kty"`
	Kid string `json:"kid"`
	Use string `json:"use"`
	N   string `json:"n"`
	E   string `json:"e"`
	Crv string `json:"crv"`
	X   string `json:"x"`
	Y   string `json:"y"`
}

// verify checks the token's signature with the key its header names and
// returns the payload claims.
func (c *jwksCache) verify(ctx context.Context, token string) (map[string]interface{}, error) {
	signed, encodedSignature, ok := cutLast(token, '.')
	encodedHeader, encodedPayload, ok2 := strings.Cut(signed, ".")
	if !ok || !ok2 {
		return nil, errors.Unauthorized.New("malformed token")
	}

	var header struct {
		Alg string `json:"alg"`
		Kid string `json:"kid"`
	}
	if raw, err := base64.RawURLEncoding.DecodeString(encodedHeader); err != nil || json.Unmarshal(raw, &header) != nil {
		return nil, errors.Unauthorized.New("malformed token header")
	}
	signature, err := base64.RawURLEncoding.DecodeString(encodedSignature)
	if err != nil {
		return nil, errors.Unauthorized.New("malformed token signature")
	}

	key, err := c.key(ctx, header.Kid)
	if err != nil {
		return nil, err
	}

	// The algorithm must match the key's type; a token cannot pick one the
	// key was not issued for.
	digest := sha256.Sum256([]byte(signed))
	switch pub := key.(type) {
	case *rsa.PublicKey:
		ok = header.Alg == "RS256" && rsa.VerifyPKCS1v15(pub, crypto.SHA256, digest[:], signature) == nil
	case *ecdsa.PublicKey:
		ok = header.Alg == "ES256" && len(signature) == 64 &&
			ecdsa.Verify(pub, digest[:], new(big.Int).SetBytes(signature[:32]), new(big.Int).SetBytes(signature[32:]))
	default:
		ok = false
	}
	if !ok {
		return nil, errors.Unauthorized.New("invalid token signature")
	}

	payload, err := base64.RawURLEncoding.DecodeString(encodedPayload)
	if err != nil {
		return nil, errors.Unauthorized.New("malformed token payload")
	}
	var claims map[string]interface{}
	if err := json.Unmarshal(payload, &claims); err != nil {
		return nil, errors.Unauthorized.New("malformed token claims")
	}
	return claims, nil
}

// key returns the signing key for kid, fetching the key set when it has
// expired or when kid is not in it (the provider may have rotated keys).
func (c *jwksCache) key(ctx context.Context, kid string) (crypto.PublicKey, error) {
	c.mu.RLock()
	key, found := c.keys[kid]
	age := time.Since(c.fetchedAt)
	c.mu.RUnlock()
	if found && age < c.refresh {
		return key, nil
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	// Another request may have refreshed while this one waited for the lock.
	if key, found = c.keys[kid]; found && time.Since(c.fetchedAt) < c.refresh {
		return key, nil
	}
	if time.Since(c.attemptedAt) >= jwksMinRefetch {
		c.attemptedAt = time.Now()
		if err := c.fetch(ctx); err != nil {
			slog.ErrorContext(ctx, "error fetching JWKS", "url", c.url, "error", err)
		} else {
			c.fetchedAt = c.attemptedAt
		}
		key, found = c.keys[kid]
	}
	if !found {
		return nil, errors.Unauthorized.New("unknown token signing key")
	}
	// When the provider is unreachable this is an expired key, which is
	// still better than rejecting every caller.
	return key, nil
}

// fetch replaces the key set with the provider's current one. The caller
// holds c.mu.
func (c *jwksCache) fetch(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.url, nil)
	if err != nil {
		return err
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("unexpected status %d", resp.StatusCode)
	}

	var set struct {
		Keys []jwk `json:"keys"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&set); err != nil {
		return err
	}

	keys := make(map[string]crypto.PublicKey, len(set.Keys))
	for _, k := range set.Keys {
		if k.Use != "" && k.Use != "sig" {
			continue
		}
		if key := k.publicKey(); key != nil {
			keys[k.Kid] = key
		}
	}
	if len(keys) == 0 {
		return fmt.Errorf("no usable signing keys")
	}
	c.keys = keys
	return nil
}

// publicKey converts a JWK into an RSA or P-256 public key, or nil when the
// key is of another kind or malformed.
func (k jwk) publicKey() crypto.PublicKey {
	switch k.Kty {
	case "RSA":
		n, errN := base64.RawURLEncoding.DecodeString(k.N)
		e, errE := base64.RawURLEncoding.DecodeString(k.E)
		if errN != nil || errE != nil || len(n) < 256 || len(e) == 0 || len(e) > 4 {
			return nil
		}
		exponent := 0
		for _, b := range e {
			exponent = exponent<<8 | int(b)
		}
		return &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: exponent}
	case "EC":
		x, errX := base64.RawURLEncoding.DecodeString(k.X)
		y, errY := base64.RawURLEncoding.DecodeString(k.Y)
		if k.Crv != "P-256" || errX != nil || errY != nil || len(x) != 32 || len(y) != 32 {
			return nil
		}
		// Rejects points that are not on the curve.
		if _, err := ecdh.P256().NewPublicKey(append(append([]byte{4}, x...), y...)); err != nil {
			return nil
		}
		return &ecdsa.PublicKey{Curve: elliptic.P256(), X: new(big.Int).SetBytes(x), Y: new(big.Int).SetBytes(y)}
	}
	return nil
}

func cutLast(s string, sep byte) (before, after string, found bool) {
	if i := strings.LastIndexByte(s, sep); i >= 0 {
		return s[:i], s[i+1:], true
	}
	return s, "", false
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
