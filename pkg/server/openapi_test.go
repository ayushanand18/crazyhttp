package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ayushanand18/crazyhttp/pkg/types"
)

type createUserRequest struct {
	Name  string `json:"name"`
	Email string `json:"email,omitempty"`
	Age   int    `json:"age"`
}

type createUserResponse struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type nestedResponse struct {
	User  createUserResponse `json:"user"`
	Count int64              `json:"count"`
	Tags  []string           `json:"tags,omitempty"`
	Draft *string            `json:"draft,omitempty"`
}

func newDocsServer() *server {
	ctx := context.Background()
	s := NewHttpServer(ctx).(*server)
	s.EnableDocs(types.DocsOptions{Title: "Test API", Version: "2.0.0", Description: "For tests."})
	s.POST("/users").
		WithName("Create user").
		WithDescription("Creates a single user.").
		WithTags("users").
		WithInputSchema(createUserRequest{}).
		WithOutputSchema(createUserResponse{}).
		Serve(func(ctx context.Context, req interface{}) (interface{}, error) { return nil, nil })
	s.GET("/users/{user_id}").
		Serve(func(ctx context.Context, req interface{}) (interface{}, error) { return nil, nil })
	return s
}

func TestBuildOpenAPISpec_IncludesRouteMetadata(t *testing.T) {
	spec := buildOpenAPISpec(newDocsServer())

	if spec.OpenAPI != "3.0.3" {
		t.Fatalf("expected openapi 3.0.3, got %q", spec.OpenAPI)
	}
	if spec.Info.Title != "Test API" || spec.Info.Version != "2.0.0" {
		t.Fatalf("unexpected info: %+v", spec.Info)
	}

	post, ok := spec.Paths["/users"]["post"]
	if !ok {
		t.Fatalf("expected POST /users in spec, paths: %v", spec.Paths)
	}
	if post.Summary != "Create user" || post.Description != "Creates a single user." {
		t.Errorf("summary/description not carried over: %+v", post)
	}
	if len(post.Tags) != 1 || post.Tags[0] != "users" {
		t.Errorf("expected tags [users], got %v", post.Tags)
	}
	if post.OperationID != "create_user" {
		t.Errorf("expected operationId create_user, got %q", post.OperationID)
	}
	if post.RequestBody == nil {
		t.Fatalf("expected requestBody for POST with input schema")
	}
	props, ok := post.RequestBody.Content["application/json"].Schema["properties"].(map[string]interface{})
	if !ok {
		t.Fatalf("request schema missing properties: %v", post.RequestBody.Content["application/json"].Schema)
	}
	if _, ok := props["name"]; !ok {
		t.Errorf("expected name property in request schema, got %v", props)
	}
	respSchema := post.Responses["200"].Content["application/json"].Schema
	if respSchema["type"] != "object" {
		t.Errorf("expected object response schema, got %v", respSchema)
	}
}

func TestBuildOpenAPISpec_PathParamsAndGetHasNoBody(t *testing.T) {
	spec := buildOpenAPISpec(newDocsServer())

	get, ok := spec.Paths["/users/{user_id}"]["get"]
	if !ok {
		t.Fatalf("expected GET /users/{user_id}, paths: %v", spec.Paths)
	}
	if get.RequestBody != nil {
		t.Errorf("GET must not have a requestBody")
	}
	if len(get.Parameters) != 1 || get.Parameters[0].Name != "user_id" || get.Parameters[0].In != "path" || !get.Parameters[0].Required {
		t.Errorf("unexpected path parameters: %+v", get.Parameters)
	}
}

func TestSchemaFromValue_StructRules(t *testing.T) {
	schema := schemaFromValue(createUserRequest{})

	if schema["type"] != "object" {
		t.Fatalf("expected object schema, got %v", schema)
	}
	required, _ := schema["required"].([]string)
	// email is omitempty -> optional; name and age are required.
	if len(required) != 2 {
		t.Fatalf("expected 2 required fields, got %v", required)
	}
	props := schema["properties"].(map[string]interface{})
	if props["age"].(map[string]interface{})["type"] != "integer" {
		t.Errorf("expected integer age, got %v", props["age"])
	}
}

func TestSchemaFromValue_NestedAndPointer(t *testing.T) {
	schema := schemaFromValue(nestedResponse{})
	props := schema["properties"].(map[string]interface{})

	user := props["user"].(map[string]interface{})
	if user["type"] != "object" {
		t.Fatalf("expected nested object, got %v", user)
	}
	if got := props["count"].(map[string]interface{})["format"]; got != "int64" {
		t.Errorf("expected int64 format, got %v", got)
	}
	if got := props["tags"].(map[string]interface{})["type"]; got != "array" {
		t.Errorf("expected array tags, got %v", got)
	}
	// Pointer fields are never required.
	for _, name := range schema["required"].([]string) {
		if name == "draft" {
			t.Errorf("pointer field draft must not be required")
		}
	}
}

func TestSchemaFromValue_PrimitiveAndNil(t *testing.T) {
	if got := schemaFromValue("hello")["type"]; got != "string" {
		t.Errorf("expected string schema, got %v", got)
	}
	if got := schemaFromValue(nil)["type"]; got != "object" {
		t.Errorf("expected object fallback for nil, got %v", got)
	}
	// A sample []byte payload maps to a byte string, not an array of ints.
	if got := schemaFromValue([]byte("x")); got["format"] != "byte" {
		t.Errorf("expected byte format, got %v", got)
	}
}

func TestOpenAPIPath_StripsRegexConstraint(t *testing.T) {
	if got := openAPIPath("/files/{name:[a-z]+}"); got != "/files/{name}" {
		t.Errorf("expected /files/{name}, got %q", got)
	}
	if got := openAPIPath("/plain"); got != "/plain" {
		t.Errorf("expected /plain, got %q", got)
	}
}

func TestHandleOpenAPI_ServesJSON(t *testing.T) {
	s := newDocsServer()

	req := httptest.NewRequest(http.MethodGet, "/openapi.json", nil)
	rec := httptest.NewRecorder()
	s.handleOpenAPI(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("expected JSON content type, got %q", ct)
	}
	var decoded map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &decoded); err != nil {
		t.Fatalf("response is not valid JSON: %v", err)
	}
	if decoded["openapi"] != "3.0.3" {
		t.Errorf("expected openapi field, got %v", decoded["openapi"])
	}
}

func TestHandleDocsUI_PointsAtOpenAPIPath(t *testing.T) {
	s := newDocsServer()

	req := httptest.NewRequest(http.MethodGet, "/docs", nil)
	rec := httptest.NewRecorder()
	s.handleDocsUI(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, "/openapi.json") {
		t.Errorf("docs UI must reference the openapi path, body: %s", body)
	}
	if !strings.Contains(body, "swagger-ui") {
		t.Errorf("docs UI must load Swagger UI")
	}
}

func TestDocsPaths_DefaultAndCustom(t *testing.T) {
	s := &server{}
	if s.openAPIPath() != "/openapi.json" || s.docsPath() != "/docs" {
		t.Errorf("unexpected defaults: %q %q", s.openAPIPath(), s.docsPath())
	}
	s.docs = types.DocsOptions{DocsPath: "/reference", OpenAPIPath: "/spec.json"}
	if s.openAPIPath() != "/spec.json" || s.docsPath() != "/reference" {
		t.Errorf("custom paths not honoured: %q %q", s.openAPIPath(), s.docsPath())
	}
}

func TestBuildOpenAPISpec_SecuritySchemes(t *testing.T) {
	s := newDocsServer()
	s.WithSecurity(types.SecurityBearer, JWTAuth([]byte("secret")))
	s.GET("/reports").
		WithSecurity(types.SecurityAPIKey("X-API-Key"), APIKeyAuth("X-API-Key", nil)).
		Serve(okHandler)

	raw, err := json.Marshal(buildOpenAPISpec(s))
	if err != nil {
		t.Fatal(err)
	}
	var spec struct {
		Security   []map[string][]string
		Components struct {
			SecuritySchemes map[string]map[string]string
		}
		Paths map[string]map[string]struct {
			Security  []map[string][]string
			Responses map[string]interface{}
		}
	}
	if err := json.Unmarshal(raw, &spec); err != nil {
		t.Fatal(err)
	}

	if len(spec.Security) != 1 || spec.Security[0]["bearerAuth"] == nil {
		t.Fatalf("expected a document-wide bearer requirement, got %v", spec.Security)
	}
	if got := spec.Components.SecuritySchemes["bearerAuth"]; got["type"] != "http" || got["scheme"] != "bearer" {
		t.Fatalf("unexpected bearer scheme %v", got)
	}
	if got := spec.Components.SecuritySchemes["apiKeyAuth"]; got["type"] != "apiKey" || got["in"] != "header" || got["name"] != "X-API-Key" {
		t.Fatalf("unexpected api key scheme %v", got)
	}

	reports := spec.Paths["/reports"]["get"]
	if len(reports.Security) != 1 || len(reports.Security[0]) != 2 {
		t.Fatalf("a secured route must require the server scheme and its own together, got %v", reports.Security)
	}
	if _, ok := reports.Responses["401"]; !ok {
		t.Fatal("a secured route must document its 401 response")
	}
}

func TestBuildOpenAPISpec_NoSecurityByDefault(t *testing.T) {
	raw, _ := json.Marshal(buildOpenAPISpec(newDocsServer()))
	if strings.Contains(string(raw), "securitySchemes") || strings.Contains(string(raw), `"security"`) {
		t.Fatalf("a server without WithSecurity must not emit security, got %s", raw)
	}
}
