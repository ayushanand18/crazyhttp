# OpenAPI / Swagger docs

crazyhttp generates an OpenAPI 3.0.3 document from the routes you already registered — no annotations, no separate spec file, no code generation step. The document is rebuilt on every request, so it cannot drift from the code.

## Turn it on

One call before `ListenAndServe`:

```go
server.EnableDocs(types.DocsOptions{
	Title:       "Users API",
	Description: "Example API documented automatically by crazyhttp.",
	Version:     "1.0.0",
})
```

| Endpoint | Content |
| --- | --- |
| `GET /openapi.json` | The generated OpenAPI document |
| `GET /docs` | Swagger UI rendering that document |

Both paths are configurable through `DocsPath` and `OpenAPIPath` in `types.DocsOptions`. Empty fields fall back to `crazyhttp API` / `0.1.0` and the paths above.

## Describe each route

The familiar metadata methods feed the document directly:

```go
server.POST("/users").
	WithName("Create user").                 // -> summary + operationId
	WithDescription("Creates a single user."). // -> description
	WithTags("users").                        // -> tags (grouping in the UI)
	WithInputSchema(CreateUserRequest{}).     // -> requestBody schema
	WithOutputSchema(UserResponse{}).         // -> 200 response schema
	Serve(createUser)
```

- `WithInputSchema` only produces a `requestBody` for `POST`, `PUT` and `PATCH`.
- Path parameters are read from the route pattern itself: `/users/{user_id}` becomes a required string path parameter, and a mux regex constraint such as `{name:[a-z]+}` is stripped for OpenAPI.
- Routes without metadata still appear, with a generated `operationId` and a bare `200` response.

## How schemas are derived

The sample value passed to `WithInputSchema` / `WithOutputSchema` is inspected by reflection; only its type matters, so pass `MyStruct{}` or `&MyStruct{}`.

| Go shape | JSON Schema |
| --- | --- |
| `string` / `bool` | `string` / `boolean` |
| `int`, `int32` / `int64` | `integer` (`int32` / `int64` format) |
| `float32` / `float64` | `number` (`float` / `double`) |
| `[]byte` | `string` with `byte` format |
| `[]T` | `array` of `T` |
| `map[string]T` | `object` with `additionalProperties` |
| struct | `object`; field names come from `json` tags |
| `json:"-"` field | omitted |
| `json:",omitempty"` or pointer field | optional (absent from `required`) |

Recursive types stop expanding instead of looping forever. A `json.RawMessage` sample is embedded as-is when you need to hand-write a schema.

## Notes

- WebSocket routes are not part of the OpenAPI document; OpenAPI 3.0 has no channel model for them.
- If you already registered a route on `/docs` or `/openapi.json`, your handler wins and the generated one is skipped with a log warning.
- The Swagger UI assets load from a CDN, but the OpenAPI document itself is always served by your own process.

A complete runnable version lives in `examples/swagger/` in the repository.

## Authentication in the document

Middleware are plain functions, so the generator cannot see that a route is protected. Attach auth with `WithSecurity` instead of `Use` / `WithBeforeServe` and the scheme is documented as well as enforced:

```go
// Every route requires a bearer token.
server.WithSecurity(types.SecurityBearer, crazyserver.JWTAuth(secret))

// This route also requires an API key.
server.GET("/reports").
	WithSecurity(types.SecurityAPIKey("X-API-Key"), crazyserver.APIKeyAuth("X-API-Key", keys)).
	Serve(handler)
```

The document then carries `components.securitySchemes`, a top-level `security` requirement, a per-operation one where a route adds its own, and a `401` response on secured operations. `types.SecurityBasic`, `types.SecurityBearer` and `types.SecurityAPIKey(header)` cover the built-in middleware; fill in a `types.SecurityScheme` yourself for anything else.
