// Package validate checks decoded request structs against `validate` tags.
//
// Supported rules (comma-separated, e.g. `validate:"required,min=2,max=50"`):
//
//	required     value must not be the zero value
//	min=N        string/slice length or numeric value must be >= N
//	max=N        string/slice length or numeric value must be <= N
//	email        string must look like an email address
//	omitempty    skip the remaining rules when the value is zero
package validate

import (
	"fmt"
	"reflect"
	"regexp"
	"strconv"
	"strings"
)

var emailPattern = regexp.MustCompile(`^[^@\s]+@[^@\s]+\.[^@\s]+$`)

// Validate inspects v, which must be a struct or a pointer to one, and
// returns a map of field name (from the `json` tag) to the first rule that
// field failed. An empty map means the value is valid.
func Validate(v interface{}) (map[string]string, error) {
	if v == nil {
		return nil, fmt.Errorf("validate: nil value")
	}
	rv := reflect.ValueOf(v)
	for rv.Kind() == reflect.Pointer {
		if rv.IsNil() {
			return nil, fmt.Errorf("validate: nil pointer")
		}
		rv = rv.Elem()
	}
	if rv.Kind() != reflect.Struct {
		return nil, fmt.Errorf("validate: expected struct, got %s", rv.Kind())
	}

	failures := make(map[string]string)
	validateStruct(rv, "", failures)
	return failures, nil
}

func validateStruct(rv reflect.Value, prefix string, failures map[string]string) {
	rt := rv.Type()
	for i := 0; i < rt.NumField(); i++ {
		field := rt.Field(i)
		if field.PkgPath != "" {
			continue // unexported
		}
		name := jsonName(field)
		if name == "-" {
			continue
		}
		if prefix != "" {
			name = prefix + "." + name
		}

		fv := rv.Field(i)
		if rule, failed := checkField(fv, field.Tag.Get("validate")); failed {
			failures[name] = rule
			continue
		}

		// Recurse into nested structs so nested payloads are checked too.
		nested := fv
		for nested.Kind() == reflect.Pointer {
			if nested.IsNil() {
				break
			}
			nested = nested.Elem()
		}
		if nested.IsValid() && nested.Kind() == reflect.Struct {
			validateStruct(nested, name, failures)
		}
	}
}

func checkField(fv reflect.Value, tag string) (string, bool) {
	if tag == "" {
		return "", false
	}
	for _, rule := range strings.Split(tag, ",") {
		rule = strings.TrimSpace(rule)
		switch {
		case rule == "omitempty":
			if fv.IsZero() {
				return "", false
			}
		case rule == "required":
			if fv.IsZero() {
				return "required", true
			}
		case rule == "email":
			if fv.Kind() == reflect.String && fv.String() != "" && !emailPattern.MatchString(fv.String()) {
				return "email", true
			}
		case strings.HasPrefix(rule, "min="):
			if !withinBound(fv, rule[4:], true) {
				return "min", true
			}
		case strings.HasPrefix(rule, "max="):
			if !withinBound(fv, rule[4:], false) {
				return "max", true
			}
		}
	}
	return "", false
}

func withinBound(fv reflect.Value, raw string, isMin bool) bool {
	bound, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		return true // a malformed rule never fails user data
	}

	var actual float64
	switch fv.Kind() {
	case reflect.String, reflect.Slice, reflect.Array, reflect.Map:
		actual = float64(fv.Len())
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		actual = float64(fv.Int())
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		actual = float64(fv.Uint())
	case reflect.Float32, reflect.Float64:
		actual = fv.Float()
	default:
		return true
	}

	if isMin {
		return actual >= bound
	}
	return actual <= bound
}

func jsonName(field reflect.StructField) string {
	tag := field.Tag.Get("json")
	if tag == "" {
		return field.Name
	}
	name, _, _ := strings.Cut(tag, ",")
	if name == "" {
		return field.Name
	}
	return name
}
