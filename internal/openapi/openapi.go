// Package openapi builds an OpenAPI 3.1 document from the route table. The
// server serves the document, so it always matches the running server.
package openapi

import (
	"fmt"
	"net/http"
	"reflect"
	"regexp"
	"strconv"
	"strings"

	"jump-pad/internal/api"
)

// wildcard finds the {name} parts of a route pattern.
var wildcard = regexp.MustCompile(`\{(\w+)\}`)

// errorSchema is the shape of every JSON error.
var errorSchema = map[string]any{
	"type":       "object",
	"properties": map[string]any{"error": map[string]any{"type": "string"}},
	"required":   []string{"error"},
}

// Document returns the OpenAPI document for routes. base is the base_url
// setting, and createTokenSet says whether the create routes need a token.
func Document(routes []api.Route, base string, createTokenSet bool) map[string]any {
	paths := map[string]any{}
	for _, route := range routes {
		operations, ok := paths[route.Pattern].(map[string]any)
		if !ok {
			operations = map[string]any{}
			paths[route.Pattern] = operations
		}
		operations[strings.ToLower(route.Method)] = operation(route, createTokenSet)
	}

	return map[string]any{
		"openapi": "3.1.0",
		"info":    map[string]any{"title": "jump-pad", "version": "1"},
		"servers": []any{map[string]any{"url": base}},
		"paths":   paths,
		"components": map[string]any{
			"schemas": map[string]any{"Error": errorSchema},
			"securitySchemes": map[string]any{
				"createToken":      tokenScheme("header", "X-Auth-Token", "The create token, set by auth_token."),
				"createTokenQuery": tokenScheme("query", "token", "The create token as a query parameter, on plain text routes only."),
				"adminToken":       tokenScheme("header", "X-Auth-Token", "The admin token, set by admin_token."),
			},
		},
	}
}

// operation describes one route.
func operation(route api.Route, createTokenSet bool) map[string]any {
	described := map[string]any{"summary": route.Summary, "responses": responses(route)}
	if parameters := pathParameters(route); len(parameters) > 0 {
		described["parameters"] = parameters
	}
	if body := requestBody(route); body != nil {
		described["requestBody"] = body
	}
	if security := security(route, createTokenSet); security != nil {
		described["security"] = security
	}
	return described
}

// pathParameters describes each {name} of the pattern. A route with no
// body lists its path fields in Params, which gives the description.
func pathParameters(route api.Route) []any {
	var parameters []any
	for _, match := range wildcard.FindAllStringSubmatch(route.Pattern, -1) {
		parameter := map[string]any{"name": match[1], "in": "path", "required": true, "schema": map[string]any{"type": "string"}}
		if !hasBody(route) {
			for _, param := range route.Params {
				if param.Name == match[1] {
					parameter["description"] = param.Description
				}
			}
		}
		parameters = append(parameters, parameter)
	}
	return parameters
}

// requestBody describes the fields of a POST or a PUT, which arrive as
// JSON or as form data.
func requestBody(route api.Route) map[string]any {
	if !hasBody(route) || len(route.Params) == 0 {
		return nil
	}
	properties := map[string]any{}
	var required []string
	for _, param := range route.Params {
		kind := param.Type
		if kind == "" {
			kind = "string"
		}
		properties[param.Name] = map[string]any{"type": kind, "description": param.Description}
		if param.Required {
			required = append(required, param.Name)
		}
	}
	schema := map[string]any{"type": "object", "properties": properties}
	if len(required) > 0 {
		schema["required"] = required
	}
	content := map[string]any{"application/x-www-form-urlencoded": map[string]any{"schema": schema}}
	if !route.Page {
		content["application/json"] = map[string]any{"schema": schema}
	}
	return map[string]any{"required": true, "content": content}
}

// responses describes the success answer, the errors, and the 429 of a
// route under the create limit.
func responses(route api.Route) map[string]any {
	status := successStatus(route)
	success := map[string]any{"description": http.StatusText(status)}
	if route.JSON && route.Answer != nil {
		success["content"] = map[string]any{"application/json": map[string]any{"schema": schemaFor(reflect.TypeOf(route.Answer))}}
	}

	errorContent := map[string]any{"text/plain": map[string]any{"schema": map[string]any{"type": "string"}}}
	if route.JSON {
		errorContent = map[string]any{"application/json": map[string]any{"schema": map[string]any{"$ref": "#/components/schemas/Error"}}}
	}

	described := map[string]any{
		strconv.Itoa(status): success,
		"default":            map[string]any{"description": "An error.", "content": errorContent},
	}
	if route.Limited {
		described["429"] = map[string]any{"description": "Over the create limit. The Retry-After header says how many seconds to wait.", "content": errorContent}
	}
	return described
}

// successStatus is the status of a route that worked.
func successStatus(route api.Route) int {
	if route.Status != 0 {
		return route.Status
	}
	switch route.Method {
	case "POST":
		return http.StatusCreated
	case "PUT", "DELETE":
		return http.StatusNoContent
	}
	return http.StatusOK
}

// security names the token a route needs. A create route needs none when
// no create token is set, and a JSON route takes no query parameter.
func security(route api.Route, createTokenSet bool) []any {
	switch {
	case route.Page:
		return nil // a form sends its token as a body field, listed in the request body
	case route.Access == api.AdminToken:
		return []any{map[string]any{"adminToken": []string{}}}
	case route.Access == api.CreateToken && createTokenSet && route.JSON:
		return []any{map[string]any{"createToken": []string{}}}
	case route.Access == api.CreateToken && createTokenSet:
		return []any{map[string]any{"createToken": []string{}}, map[string]any{"createTokenQuery": []string{}}}
	}
	return nil
}

// tokenScheme describes one way to send a token.
func tokenScheme(in, name, description string) map[string]any {
	return map[string]any{"type": "apiKey", "in": in, "name": name, "description": description}
}

// hasBody says whether a route reads a request body.
func hasBody(route api.Route) bool {
	return route.Method == "POST" || route.Method == "PUT"
}

// schemaFor turns a Go type into a JSON schema, by its json tags. A pointer
// can be null. A type with no JSON form stops the program, because the
// route table is wrong.
func schemaFor(t reflect.Type) map[string]any {
	switch t.Kind() {
	case reflect.Pointer:
		inner := schemaFor(t.Elem())
		inner["type"] = []any{inner["type"], "null"}
		return inner
	case reflect.String:
		return map[string]any{"type": "string"}
	case reflect.Bool:
		return map[string]any{"type": "boolean"}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return map[string]any{"type": "integer"}
	case reflect.Float32, reflect.Float64:
		return map[string]any{"type": "number"}
	case reflect.Slice, reflect.Array:
		return map[string]any{"type": "array", "items": schemaFor(t.Elem())}
	case reflect.Map:
		return map[string]any{"type": "object", "additionalProperties": schemaFor(t.Elem())}
	case reflect.Struct:
		properties := map[string]any{}
		var required []string
		addFields(t, properties, &required)
		schema := map[string]any{"type": "object", "properties": properties}
		if len(required) > 0 {
			schema["required"] = required
		}
		return schema
	}
	panic(fmt.Sprintf("openapi: %s has no JSON schema", t))
}

// addFields adds the JSON fields of a struct, and of the structs it embeds.
// A field with omitempty is optional, and every other field is required.
func addFields(t reflect.Type, properties map[string]any, required *[]string) {
	for i := range t.NumField() {
		field := t.Field(i)
		if field.Anonymous && field.Type.Kind() == reflect.Struct {
			addFields(field.Type, properties, required)
			continue
		}
		name, options, _ := strings.Cut(field.Tag.Get("json"), ",")
		if !field.IsExported() || name == "-" {
			continue
		}
		if name == "" {
			name = field.Name
		}
		properties[name] = schemaFor(field.Type)
		if !strings.Contains(options, "omitempty") {
			*required = append(*required, name)
		}
	}
}
