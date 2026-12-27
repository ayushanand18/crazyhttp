## To Do
> List of tasks/plan of action.

### Feature Implementations
+ [x] naive H/1; H/2 and H/3 server; advertise alt-svc in H/2.
+ [x] slug based request handling
+ [x] requests params handling
+ [x] simple JSON responses
+ [x] streaming responses (LLM/media streaming use cases)
+ [x] custom encoders/decoder
+ [x] media/file responses
+ [x] support plain simple http (without TLS)
+ [x] generic middlewares server-wide (Use / UseResponse)
+ [x] endpoint specific middlewares
+ [x] web-security (csrf, cors) via WithCORS / WithCSRF
+ [x] auth support (basic auth; jwt auth; api keys; oauth with jwks; rbac) as builtin middleware
+ [x] out of the box rate limiting support (per-key buckets, real 429)
+ [x] monitoring (prometheus metrics, otel tracing, access logs, pprof, health checks)
+ [x] MCP server (tools, resources, prompts over streamable HTTP)
+ [x] automatic Swagger/OpenAPI docs from routes (EnableDocs -> /docs + /openapi.json)
+ [ ] route groups (shared prefix + middleware bundle)
+ [x] request validation from struct tags (422 with field errors)
+ [x] request-id in context, /health by default, graceful shutdown

### Documentation
+ [ ] design document
+ [ ] tooling/better examples in readme
+ [ ] public API coverage
+ [x] MkDocs site in docs/ built in CI and published to gh-pages (.github/workflows/docs.yml)

### Tests
+ [ ] 100% coverage for all internal functions
+ [ ] unittests for race-around
+ [ ] performance and benchmarking tests
