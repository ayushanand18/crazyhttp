package server

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/ayushanand18/crazyhttp/pkg/constants"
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
