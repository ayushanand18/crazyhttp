package main

import (
	"context"
	"log"

	"github.com/ayushanand18/crazyhttp/pkg/constants"
	crazyserver "github.com/ayushanand18/crazyhttp/pkg/server"
	"github.com/ayushanand18/crazyhttp/pkg/types"
)

type CreateUserRequest struct {
	Name  string `json:"name"`
	Email string `json:"email,omitempty"`
}

type UserResponse struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email,omitempty"`
}

func main() {
	ctx := context.Background()

	server := crazyserver.NewHttpServer(ctx)
	if err := server.Initialize(ctx); err != nil {
		log.Fatalf("Server failed to Initialize: %v", err)
	}

	server.EnableDocs(types.DocsOptions{
		Title:       "Users API",
		Description: "Example API documented automatically by crazyhttp.",
		Version:     "1.0.0",
	})

	server.POST("/users").
		WithName("Create user").
		WithDescription("Creates a single user.").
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
		WithName("Get user").
		WithDescription("Returns one user by id.").
		WithTags("users").
		WithOutputSchema(UserResponse{}).
		Serve(func(ctx context.Context, request interface{}) (interface{}, error) {
			pathValues := ctx.Value(constants.HttpRequestPathValues).(map[string]string)
			return UserResponse{ID: pathValues["user_id"], Name: "Ada"}, nil
		})

	if err := server.ListenAndServe(ctx); err != nil {
		log.Fatalf("Server failed to start: %v", err)
	}
}
