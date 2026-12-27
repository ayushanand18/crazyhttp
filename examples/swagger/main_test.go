package main_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/ayushanand18/crazyhttp/pkg/constants"
	crazyserver "github.com/ayushanand18/crazyhttp/pkg/server"
	"github.com/ayushanand18/crazyhttp/pkg/types"
)

const testAddr = "localhost:4453"

type CreateUserRequest struct {
	Name  string `json:"name"`
	Email string `json:"email,omitempty"`
}

type UserResponse struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email,omitempty"`
}

// noBodyDecoder skips JSON decoding — safe for requests with no body (e.g. GET).
func noBodyDecoder(ctx context.Context, r *http.Request) (context.Context, interface{}, error) {
	return ctx, nil, nil
}

func TestMain(m *testing.M) {
	ctx := context.Background()

	server := crazyserver.NewHttpServer(ctx)
	if err := server.Initialize(ctx); err != nil {
		fmt.Fprintf(os.Stderr, "Initialize failed: %v\n", err)
		os.Exit(1)
	}

	server.EnableDocs(types.DocsOptions{Title: "Users API", Version: "1.0.0"})

	server.POST("/users").
		WithName("Create user").
		WithTags("users").
		WithInputSchema(CreateUserRequest{}).
		WithOutputSchema(UserResponse{}).
		Serve(func(ctx context.Context, request interface{}) (interface{}, error) {
			req, err := crazyserver.DecodeJsonRequest[CreateUserRequest](request)
			if err != nil {
				return nil, err
			}
			return UserResponse{ID: "1", Name: req.Name, Email: req.Email}, nil
		})

	server.GET("/users/{user_id}").
		WithDecoder(noBodyDecoder).
		WithName("Get user").
		WithTags("users").
		WithOutputSchema(UserResponse{}).
		Serve(func(ctx context.Context, request interface{}) (interface{}, error) {
			pathValues := ctx.Value(constants.HttpRequestPathValues).(map[string]string)
			return UserResponse{ID: pathValues["user_id"], Name: "Ada"}, nil
		})

	go func() {
		_ = server.ListenAndServe(ctx)
	}()
	time.Sleep(200 * time.Millisecond)

	os.Exit(m.Run())
}

func TestDocs_OpenAPIJSON(t *testing.T) {
	resp, err := http.Get(fmt.Sprintf("http://%s/openapi.json", testAddr))
	if err != nil {
		t.Fatalf("Request failed: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("Expected 200 OK, got %d", resp.StatusCode)
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("Failed to read body: %v", err)
	}

	var spec struct {
		OpenAPI string `json:"openapi"`
		Info    struct {
			Title   string `json:"title"`
			Version string `json:"version"`
		} `json:"info"`
		Paths map[string]map[string]struct {
			Summary string   `json:"summary"`
			Tags    []string `json:"tags"`
		} `json:"paths"`
	}
	if err := json.Unmarshal(body, &spec); err != nil {
		t.Fatalf("OpenAPI document is not valid JSON: %v", err)
	}
	if spec.OpenAPI != "3.0.3" || spec.Info.Title != "Users API" {
		t.Errorf("Unexpected document header: %+v", spec)
	}
	post, ok := spec.Paths["/users"]["post"]
	if !ok {
		t.Fatalf("Expected POST /users in document, paths: %v", spec.Paths)
	}
	if post.Summary != "Create user" {
		t.Errorf("Expected summary 'Create user', got %q", post.Summary)
	}
	if _, ok := spec.Paths["/users/{user_id}"]["get"]; !ok {
		t.Errorf("Expected GET /users/{user_id} in document, paths: %v", spec.Paths)
	}
}

func TestDocs_SwaggerUI(t *testing.T) {
	resp, err := http.Get(fmt.Sprintf("http://%s/docs", testAddr))
	if err != nil {
		t.Fatalf("Request failed: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("Expected 200 OK, got %d", resp.StatusCode)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("Failed to read body: %v", err)
	}
	if !strings.Contains(string(body), "/openapi.json") {
		t.Errorf("Docs UI must point at /openapi.json")
	}
}

func TestDocs_UserRouteStillWorks(t *testing.T) {
	resp, err := http.Get(fmt.Sprintf("http://%s/users/123", testAddr))
	if err != nil {
		t.Fatalf("Request failed: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("Expected 200 OK, got %d", resp.StatusCode)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("Failed to read body: %v", err)
	}
	var user UserResponse
	if err := json.Unmarshal(body, &user); err != nil {
		t.Fatalf("Failed to parse user response: %v", err)
	}
	if user.ID != "123" {
		t.Errorf("Expected user id 123, got %q", user.ID)
	}
}
