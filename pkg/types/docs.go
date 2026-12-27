package types

// DocsOptions specifies configuration settings for the automatically
// generated OpenAPI documentation.
//
// Fields
//
//	Title:       Title of the API shown in the documentation UI.
//	Description: Long-form description of the API.
//	Version:     Version string of the API (e.g. "1.0.0").
//	DocsPath:    Path where the interactive Swagger UI is served.
//	             Defaults to "/docs" when empty.
//	OpenAPIPath: Path where the OpenAPI JSON document is served.
//	             Defaults to "/openapi.json" when empty.
type DocsOptions struct {
	Title       string // title of the API
	Description string // description of the API
	Version     string // version of the API
	DocsPath    string // path for the Swagger UI, defaults to "/docs"
	OpenAPIPath string // path for the OpenAPI JSON, defaults to "/openapi.json"
}
