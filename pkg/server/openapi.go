package server

import (
	"encoding/json"
	"reflect"
	"sort"
	"strings"

	"github.com/ayushanand18/crazyhttp/pkg/constants"
	"github.com/ayushanand18/crazyhttp/pkg/types"
)

// OpenAPI document model (subset of OpenAPI 3.0.3 that this library emits).
type openAPISpec struct {
	OpenAPI string                                 `json:"openapi"`
	Info    openAPIInfo                            `json:"info"`
	Paths   map[string]map[string]openAPIOperation `json:"paths"`

	Components *openAPIComponents    `json:"components,omitempty"`
	Security   []map[string][]string `json:"security,omitempty"`
}

type openAPIComponents struct {
	SecuritySchemes map[string]openAPISecurityScheme `json:"securitySchemes"`
}

type openAPISecurityScheme struct {
	Type         string `json:"type"`
	Scheme       string `json:"scheme,omitempty"`
	BearerFormat string `json:"bearerFormat,omitempty"`
	In           string `json:"in,omitempty"`
	Name         string `json:"name,omitempty"`
}

type openAPIInfo struct {
	Title       string `json:"title"`
	Description string `json:"description,omitempty"`
	Version     string `json:"version"`
}

type openAPIOperation struct {
	OperationID string                     `json:"operationId,omitempty"`
	Summary     string                     `json:"summary,omitempty"`
	Description string                     `json:"description,omitempty"`
	Tags        []string                   `json:"tags,omitempty"`
	Parameters  []openAPIParameter         `json:"parameters,omitempty"`
	RequestBody *openAPIRequestBody        `json:"requestBody,omitempty"`
	Responses   map[string]openAPIResponse `json:"responses"`
	Security    []map[string][]string      `json:"security,omitempty"`
}

type openAPIParameter struct {
	Name     string                 `json:"name"`
	In       string                 `json:"in"`
	Required bool                   `json:"required"`
	Schema   map[string]interface{} `json:"schema"`
}

type openAPIRequestBody struct {
	Required bool                        `json:"required"`
	Content  map[string]openAPIMediaType `json:"content"`
}

type openAPIResponse struct {
	Description string                      `json:"description"`
	Content     map[string]openAPIMediaType `json:"content,omitempty"`
}

type openAPIMediaType struct {
	Schema map[string]interface{} `json:"schema,omitempty"`
}

// buildOpenAPISpec assembles an OpenAPI document from every route registered
// on the server. It only reads the metadata already collected on each method
// (name, description, tags, input/output schemas), so routes need no extra
// annotation to appear in the document.
func buildOpenAPISpec(s *server) openAPISpec {
	title := s.docs.Title
	if title == "" {
		title = "crazyhttp API"
	}
	version := s.docs.Version
	if version == "" {
		version = "0.1.0"
	}

	spec := openAPISpec{
		OpenAPI: "3.0.3",
		Info: openAPIInfo{
			Title:       title,
			Description: s.docs.Description,
			Version:     version,
		},
		Paths: make(map[string]map[string]openAPIOperation),
	}

	patterns := make([]string, 0, len(s.routeMatchMap))
	for pattern := range s.routeMatchMap {
		patterns = append(patterns, pattern)
	}
	sort.Strings(patterns)

	schemes := make(map[string]openAPISecurityScheme)
	spec.Security = securityRequirement(schemes, s.security)

	for _, pattern := range patterns {
		methods := s.routeMatchMap[pattern]
		pathItem := make(map[string]openAPIOperation, len(methods))
		for httpMethod, m := range methods {
			op := buildOperation(pattern, httpMethod, m)
			if len(m.security) > 0 {
				// A route's own schemes apply on top of the server-wide ones.
				op.Security = securityRequirement(schemes, s.security, m.security)
			}
			if len(s.security)+len(m.security) > 0 {
				op.Responses["401"] = openAPIResponse{Description: "Unauthorized"}
			}
			pathItem[strings.ToLower(string(httpMethod))] = op
		}
		spec.Paths[openAPIPath(pattern)] = pathItem
	}

	if len(schemes) > 0 {
		spec.Components = &openAPIComponents{SecuritySchemes: schemes}
	}

	return spec
}

// securityRequirement builds the OpenAPI requirement for a set of schemes
// that must all pass, and records each of them in defined. It returns nil
// when there are none.
func securityRequirement(defined map[string]openAPISecurityScheme, groups ...[]types.SecurityScheme) []map[string][]string {
	requirement := make(map[string][]string)
	for _, group := range groups {
		for _, scheme := range group {
			requirement[scheme.Name] = []string{}
			defined[scheme.Name] = openAPISecurityScheme{
				Type:         scheme.Type,
				Scheme:       scheme.Scheme,
				BearerFormat: scheme.BearerFormat,
				In:           scheme.In,
				Name:         scheme.ParamName,
			}
		}
	}
	if len(requirement) == 0 {
		return nil
	}
	return []map[string][]string{requirement}
}

func buildOperation(pattern string, httpMethod constants.HttpMethodTypes, m *method) openAPIOperation {
	op := openAPIOperation{
		Responses: map[string]openAPIResponse{
			"200": {Description: "Successful response"},
		},
	}

	if m.name != "" {
		op.Summary = m.name
		op.OperationID = operationID(m.name)
	} else {
		op.OperationID = operationID(string(httpMethod) + " " + pattern)
	}
	if m.description != "" {
		op.Description = m.description
	}
	if len(m.tags) > 0 {
		op.Tags = m.tags
	}

	if params := pathParameters(pattern); len(params) > 0 {
		op.Parameters = params
	}

	// Only verbs that carry a body get a requestBody.
	if m.inputSchema != nil && methodHasBody(httpMethod) {
		op.RequestBody = &openAPIRequestBody{
			Required: true,
			Content: map[string]openAPIMediaType{
				"application/json": {Schema: schemaFromValue(m.inputSchema)},
			},
		}
	}

	if m.outputSchema != nil {
		op.Responses["200"] = openAPIResponse{
			Description: "Successful response",
			Content: map[string]openAPIMediaType{
				"application/json": {Schema: schemaFromValue(m.outputSchema)},
			},
		}
	}

	return op
}

func methodHasBody(m constants.HttpMethodTypes) bool {
	switch m {
	case constants.HttpMethodPost, constants.HttpMethodPut, constants.HttpMethodPatch:
		return true
	default:
		return false
	}
}

// openAPIPath converts a gorilla/mux pattern to an OpenAPI path. mux uses
// {name} and {name:regex}; OpenAPI keeps {name} and drops the regex.
func openAPIPath(pattern string) string {
	var b strings.Builder
	for i := 0; i < len(pattern); {
		if pattern[i] == '{' {
			end := strings.IndexByte(pattern[i:], '}')
			if end < 0 {
				b.WriteString(pattern[i:])
				break
			}
			inner := pattern[i+1 : i+end]
			if colon := strings.IndexByte(inner, ':'); colon >= 0 {
				inner = inner[:colon]
			}
			b.WriteByte('{')
			b.WriteString(inner)
			b.WriteByte('}')
			i += end + 1
			continue
		}
		b.WriteByte(pattern[i])
		i++
	}
	return b.String()
}

func pathParameters(pattern string) []openAPIParameter {
	var params []openAPIParameter
	for i := 0; i < len(pattern); {
		open := strings.IndexByte(pattern[i:], '{')
		if open < 0 {
			break
		}
		start := i + open
		end := strings.IndexByte(pattern[start:], '}')
		if end < 0 {
			break
		}
		inner := pattern[start+1 : start+end]
		if colon := strings.IndexByte(inner, ':'); colon >= 0 {
			inner = inner[:colon]
		}
		if inner != "" {
			params = append(params, openAPIParameter{
				Name:     inner,
				In:       "path",
				Required: true,
				Schema:   map[string]interface{}{"type": "string"},
			})
		}
		i = start + end + 1
	}
	return params
}

// operationID turns a free-form name into a stable, identifier-safe ID.
func operationID(name string) string {
	var b strings.Builder
	lastSep := true
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			lastSep = false
		case r >= 'A' && r <= 'Z':
			b.WriteRune(r + ('a' - 'A'))
			lastSep = false
		default:
			if !lastSep {
				b.WriteByte('_')
				lastSep = true
			}
		}
	}
	return strings.Trim(b.String(), "_")
}

// schemaFromValue derives a JSON Schema from a sample value supplied via
// WithInputSchema / WithOutputSchema. The value may be a struct, pointer,
// slice, map, or primitive; only its type is inspected.
func schemaFromValue(v interface{}) map[string]interface{} {
	if v == nil {
		return map[string]interface{}{"type": "object"}
	}
	if raw, ok := v.(json.RawMessage); ok {
		var decoded map[string]interface{}
		if err := json.Unmarshal(raw, &decoded); err == nil && decoded != nil {
			return decoded
		}
		return map[string]interface{}{"type": "object"}
	}
	return schemaFromType(reflect.TypeOf(v), make(map[reflect.Type]bool))
}

func schemaFromType(t reflect.Type, seen map[reflect.Type]bool) map[string]interface{} {
	if t == nil {
		return map[string]interface{}{"type": "object"}
	}
	for t.Kind() == reflect.Pointer {
		if t.Elem() == nil {
			return map[string]interface{}{"type": "object"}
		}
		t = t.Elem()
	}

	switch t.Kind() {
	case reflect.String:
		return map[string]interface{}{"type": "string"}
	case reflect.Bool:
		return map[string]interface{}{"type": "boolean"}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32:
		return map[string]interface{}{"type": "integer", "format": "int32"}
	case reflect.Int64:
		return map[string]interface{}{"type": "integer", "format": "int64"}
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return map[string]interface{}{"type": "integer"}
	case reflect.Float32:
		return map[string]interface{}{"type": "number", "format": "float"}
	case reflect.Float64:
		return map[string]interface{}{"type": "number", "format": "double"}
	case reflect.Slice, reflect.Array:
		if t.Elem().Kind() == reflect.Uint8 {
			return map[string]interface{}{"type": "string", "format": "byte"}
		}
		return map[string]interface{}{
			"type":  "array",
			"items": schemaFromType(t.Elem(), seen),
		}
	case reflect.Map:
		return map[string]interface{}{
			"type":                 "object",
			"additionalProperties": schemaFromType(t.Elem(), seen),
		}
	case reflect.Struct:
		if seen[t] {
			// Recursive type: stop expanding to avoid an infinite schema.
			return map[string]interface{}{"type": "object"}
		}
		seen[t] = true
		defer delete(seen, t)

		properties := make(map[string]interface{})
		var required []string
		for i := 0; i < t.NumField(); i++ {
			field := t.Field(i)
			if field.PkgPath != "" {
				continue // unexported
			}
			name, omitEmpty, skip := jsonField(field)
			if skip {
				continue
			}
			properties[name] = schemaFromType(field.Type, seen)
			if !omitEmpty && field.Type.Kind() != reflect.Pointer {
				required = append(required, name)
			}
		}
		schema := map[string]interface{}{
			"type":       "object",
			"properties": properties,
		}
		if len(required) > 0 {
			sort.Strings(required)
			schema["required"] = required
		}
		return schema
	case reflect.Interface:
		return map[string]interface{}{"type": "object"}
	default:
		return map[string]interface{}{"type": "object"}
	}
}

// jsonField resolves the wire name of a struct field from its `json` tag.
func jsonField(field reflect.StructField) (name string, omitEmpty bool, skip bool) {
	tag := field.Tag.Get("json")
	if tag == "-" {
		return "", false, true
	}
	name = field.Name
	if tag != "" {
		parts := strings.Split(tag, ",")
		if parts[0] != "" {
			name = parts[0]
		}
		for _, opt := range parts[1:] {
			if opt == "omitempty" {
				omitEmpty = true
			}
		}
	}
	return name, omitEmpty, false
}
