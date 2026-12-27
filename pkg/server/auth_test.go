package server

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/ayushanand18/crazyhttp/pkg/constants"
	"github.com/ayushanand18/crazyhttp/pkg/errors"
	"github.com/ayushanand18/crazyhttp/pkg/types"
)

func ctxWithAuthHeader(value string) context.Context {
	ctx := context.Background()
	return context.WithValue(ctx, constants.HttpRequestHeaders, http.Header{"Authorization": []string{value}})
}

func TestBasicAuthMiddleware(t *testing.T) {
	mw := BasicAuth(map[string]string{"ada": "lovelace"})

	good := "Basic " + base64.StdEncoding.EncodeToString([]byte("ada:lovelace"))
	ctx, _, err := mw(ctxWithAuthHeader(good), nil)
	if err != nil {
		t.Fatalf("valid credentials must pass: %v", err)
	}
	if user := ctx.Value(constants.AuthenticatedUser); user != "ada" {
		t.Errorf("expected authenticated user ada, got %v", user)
	}

	bad := "Basic " + base64.StdEncoding.EncodeToString([]byte("ada:wrong"))
	if _, _, err := mw(ctxWithAuthHeader(bad), nil); err == nil {
		t.Fatal("wrong password must be rejected")
	}
	if _, _, err := mw(ctxWithAuthHeader(""), nil); err == nil {
		t.Fatal("missing header must be rejected")
	}
}

func TestBasicAuthFuncMiddleware_CustomStore(t *testing.T) {
	mw := BasicAuthFunc(func(username, password string) bool {
		return username == "grace" && password == "hopper"
	})
	good := "Basic " + base64.StdEncoding.EncodeToString([]byte("grace:hopper"))
	if _, _, err := mw(ctxWithAuthHeader(good), nil); err != nil {
		t.Fatalf("custom verifier must be honoured: %v", err)
	}
}

func makeHS256Token(t *testing.T, secret []byte, claims map[string]interface{}) string {
	t.Helper()
	header, _ := json.Marshal(map[string]string{"alg": "HS256", "typ": "JWT"})
	payload, _ := json.Marshal(claims)
	encoded := base64.RawURLEncoding.EncodeToString(header) + "." + base64.RawURLEncoding.EncodeToString(payload)
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(encoded))
	return encoded + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func TestJWTAuthMiddleware(t *testing.T) {
	secret := []byte("test-secret")
	mw := JWTAuth(secret)

	token := makeHS256Token(t, secret, map[string]interface{}{
		"sub": "ada",
		"exp": float64(time.Now().Add(time.Hour).Unix()),
	})
	ctx, _, err := mw(ctxWithAuthHeader("Bearer "+token), nil)
	if err != nil {
		t.Fatalf("valid token must pass: %v", err)
	}
	if user := ctx.Value(constants.AuthenticatedUser); user != "ada" {
		t.Errorf("expected user from sub claim, got %v", user)
	}
	if claims, ok := ctx.Value(constants.AuthClaims).(map[string]interface{}); !ok || claims["sub"] != "ada" {
		t.Errorf("claims must be exposed in context, got %v", ctx.Value(constants.AuthClaims))
	}

	// Wrong secret, expired token, and missing header all fail.
	forged := makeHS256Token(t, []byte("other-secret"), map[string]interface{}{"sub": "ada"})
	if _, _, err := mw(ctxWithAuthHeader("Bearer "+forged), nil); err == nil {
		t.Error("token signed with another secret must be rejected")
	}
	expired := makeHS256Token(t, secret, map[string]interface{}{"exp": float64(time.Now().Add(-time.Hour).Unix())})
	if _, _, err := mw(ctxWithAuthHeader("Bearer "+expired), nil); err == nil {
		t.Error("expired token must be rejected")
	}
	if _, _, err := mw(ctxWithAuthHeader(""), nil); err == nil {
		t.Error("missing header must be rejected")
	}
}

func TestJWTAuthFuncMiddleware_CustomVerifier(t *testing.T) {
	mw := JWTAuthFunc(func(_ context.Context, token string) (map[string]interface{}, error) {
		if token == "opaque-token" {
			return map[string]interface{}{"sub": "custom-user"}, nil
		}
		return nil, context.DeadlineExceeded
	})

	ctx, _, err := mw(ctxWithAuthHeader("Bearer opaque-token"), nil)
	if err != nil {
		t.Fatalf("custom verifier result must be honoured: %v", err)
	}
	if user := ctx.Value(constants.AuthenticatedUser); user != "custom-user" {
		t.Errorf("expected custom-user, got %v", user)
	}
	if _, _, err := mw(ctxWithAuthHeader("Bearer nope"), nil); err == nil {
		t.Fatal("custom verifier error must reject the request")
	}
}

func TestAPIKeyAuthMiddleware(t *testing.T) {
	mw := APIKeyAuth("X-API-Key", map[string]string{"k-123": "billing-service"})
	withKey := func(key string) context.Context {
		return context.WithValue(context.Background(), constants.HttpRequestHeaders, http.Header{"X-Api-Key": []string{key}})
	}

	ctx, _, err := mw(withKey("k-123"), nil)
	if err != nil {
		t.Fatalf("valid key rejected: %v", err)
	}
	if ctx.Value(constants.AuthenticatedUser) != "billing-service" {
		t.Fatalf("expected the key's identity in context, got %v", ctx.Value(constants.AuthenticatedUser))
	}

	for _, key := range []string{"", "k-124"} {
		if _, _, err := mw(withKey(key), nil); errors.DecodeErrorToHttpErrorStatus(err) != http.StatusUnauthorized {
			t.Fatalf("key %q: expected 401, got %v", key, err)
		}
	}
}

func TestRequireRolesMiddleware(t *testing.T) {
	mw := RequireRoles("admin", "orders:write")
	status := func(ctx context.Context) int {
		if _, _, err := mw(ctx, nil); err != nil {
			return errors.DecodeErrorToHttpErrorStatus(err)
		}
		return http.StatusOK
	}
	withClaims := func(claims map[string]interface{}) context.Context {
		return context.WithValue(context.Background(), constants.AuthClaims, claims)
	}
	user := context.WithValue(context.Background(), constants.AuthenticatedUser, "ada")

	cases := []struct {
		name string
		ctx  context.Context
		want int
	}{
		{"unauthenticated", context.Background(), http.StatusUnauthorized},
		{"authenticated without roles", user, http.StatusForbidden},
		{"roles claim", withClaims(map[string]interface{}{"roles": []interface{}{"viewer", "admin"}}), http.StatusOK},
		{"scope claim", withClaims(map[string]interface{}{"scope": "orders:read orders:write"}), http.StatusOK},
		{"scope claim prefix is not a match", withClaims(map[string]interface{}{"scope": "orders:writer"}), http.StatusForbidden},
		{"context roles", context.WithValue(user, constants.AuthRoles, []string{"admin"}), http.StatusOK},
		{"context roles win over claims", context.WithValue(withClaims(map[string]interface{}{"roles": []interface{}{"admin"}}), constants.AuthRoles, []string{"viewer"}), http.StatusForbidden},
	}
	for _, tc := range cases {
		if got := status(tc.ctx); got != tc.want {
			t.Errorf("%s: expected %d, got %d", tc.name, tc.want, got)
		}
	}
}

func signJWT(t *testing.T, alg, kid string, key crypto.Signer, claims map[string]interface{}) string {
	t.Helper()
	header, _ := json.Marshal(map[string]string{"alg": alg, "kid": kid})
	payload, _ := json.Marshal(claims)
	signed := base64.RawURLEncoding.EncodeToString(header) + "." + base64.RawURLEncoding.EncodeToString(payload)
	digest := sha256.Sum256([]byte(signed))

	var signature []byte
	switch k := key.(type) {
	case *rsa.PrivateKey:
		signature, _ = rsa.SignPKCS1v15(rand.Reader, k, crypto.SHA256, digest[:])
	case *ecdsa.PrivateKey:
		r, s, _ := ecdsa.Sign(rand.Reader, k, digest[:])
		signature = append(r.FillBytes(make([]byte, 32)), s.FillBytes(make([]byte, 32))...)
	}
	return signed + "." + base64.RawURLEncoding.EncodeToString(signature)
}

func TestOAuthJWKSMiddleware(t *testing.T) {
	rsaKey, _ := rsa.GenerateKey(rand.Reader, 2048)
	ecKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	otherKey, _ := rsa.GenerateKey(rand.Reader, 2048)
	b64 := base64.RawURLEncoding.EncodeToString

	fetches := 0
	idp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fetches++
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"keys": []map[string]string{
			{"kty": "RSA", "kid": "rsa-1", "use": "sig", "n": b64(rsaKey.N.Bytes()), "e": b64(big.NewInt(int64(rsaKey.E)).Bytes())},
			{"kty": "EC", "kid": "ec-1", "crv": "P-256", "x": b64(ecKey.X.FillBytes(make([]byte, 32))), "y": b64(ecKey.Y.FillBytes(make([]byte, 32)))},
		}})
	}))
	defer idp.Close()

	mw := OAuthJWKS(types.OAuthOptions{JWKSURL: idp.URL, Issuer: "https://idp.example.com", Audience: "orders-api"})
	claims := func(overrides map[string]interface{}) map[string]interface{} {
		c := map[string]interface{}{
			"iss": "https://idp.example.com",
			"aud": []string{"orders-api", "other-api"},
			"sub": "user-42",
			"exp": time.Now().Add(time.Hour).Unix(),
		}
		for k, v := range overrides {
			c[k] = v
		}
		return c
	}
	status := func(token string) int {
		if _, _, err := mw(ctxWithAuthHeader("Bearer "+token), nil); err != nil {
			return errors.DecodeErrorToHttpErrorStatus(err)
		}
		return http.StatusOK
	}

	ctx, _, err := mw(ctxWithAuthHeader("Bearer "+signJWT(t, "RS256", "rsa-1", rsaKey, claims(nil))), nil)
	if err != nil {
		t.Fatalf("valid RS256 token rejected: %v", err)
	}
	if ctx.Value(constants.AuthenticatedUser) != "user-42" {
		t.Fatalf("expected sub as identity, got %v", ctx.Value(constants.AuthenticatedUser))
	}
	if got := status(signJWT(t, "ES256", "ec-1", ecKey, claims(nil))); got != http.StatusOK {
		t.Fatalf("valid ES256 token: expected 200, got %d", got)
	}

	rejected := map[string]string{
		"signed by another key":   signJWT(t, "RS256", "rsa-1", otherKey, claims(nil)),
		"unknown key id":          signJWT(t, "RS256", "rsa-2", otherKey, claims(nil)),
		"wrong issuer":            signJWT(t, "RS256", "rsa-1", rsaKey, claims(map[string]interface{}{"iss": "https://evil.example.com"})),
		"wrong audience":          signJWT(t, "RS256", "rsa-1", rsaKey, claims(map[string]interface{}{"aud": "other-api"})),
		"expired":                 signJWT(t, "RS256", "rsa-1", rsaKey, claims(map[string]interface{}{"exp": time.Now().Add(-time.Minute).Unix()})),
		"algorithm not the key's": signJWT(t, "ES256", "rsa-1", ecKey, claims(nil)),
		"not a token":             "abc",
	}
	for name, token := range rejected {
		if got := status(token); got != http.StatusUnauthorized {
			t.Errorf("%s: expected 401, got %d", name, got)
		}
	}

	if fetches != 1 {
		t.Fatalf("expected the key set to be fetched once and cached, fetched %d times", fetches)
	}
}
