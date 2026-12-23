package openapi

import (
	"encoding/json"
	"reflect"
	"testing"

	"jump-pad/internal/api"
)

// thing is a sample answer: one required field, one nullable, one optional.
type thing struct {
	Name string `json:"name"`
	At   *int64 `json:"at"`
	Note string `json:"note,omitempty"`
}

// dig walks a decoded JSON document by keys and fails when a key is missing.
func dig(t *testing.T, value any, keys ...string) any {
	t.Helper()
	for _, key := range keys {
		object, ok := value.(map[string]any)
		if !ok || object[key] == nil {
			t.Fatalf("no %q under %v", key, keys)
		}
		value = object[key]
	}
	return value
}

func TestDocument(t *testing.T) {
	routes := []api.Route{{
		Method: "PUT", Pattern: "/things/{id}", Access: api.CreateToken, JSON: true, Answer: thing{},
		Params: []api.Param{{Name: "id", Required: true, Description: "New id."}},
	}, {
		Method: "GET", Pattern: "/things/{id}", Access: api.Public, Status: 302,
		Params: []api.Param{{Name: "id", Required: true, Description: "The id in the path."}},
	}}
	raw, err := json.Marshal(Document(routes, "https://jp.example", true))
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var document any
	json.Unmarshal(raw, &document)

	put := dig(t, document, "paths", "/things/{id}", "put")
	if body := dig(t, put, "requestBody", "content", "application/json", "schema", "required"); !reflect.DeepEqual(body, []any{"id"}) {
		t.Errorf("PUT body required = %v, want the id field in the body", body)
	}
	if path := dig(t, put, "parameters").([]any)[0].(map[string]any); path["in"] != "path" || path["description"] != nil {
		t.Errorf("PUT path parameter = %v, want no body field description", path)
	}
	answer := dig(t, put, "responses", "204", "content", "application/json", "schema")
	if at := dig(t, answer, "properties", "at", "type"); !reflect.DeepEqual(at, []any{"integer", "null"}) {
		t.Errorf("at type = %v, want a nullable integer", at)
	}
	if required := dig(t, answer, "required"); !reflect.DeepEqual(required, []any{"name", "at"}) {
		t.Errorf("required = %v, want name and at, and not the omitempty note", required)
	}
	if security := dig(t, put, "security"); len(security.([]any)) != 1 {
		t.Errorf("JSON create security = %v, want the header token only", security)
	}

	get := dig(t, document, "paths", "/things/{id}", "get")
	dig(t, get, "responses", "302")
	if description := dig(t, get, "parameters").([]any)[0].(map[string]any)["description"]; description != "The id in the path." {
		t.Errorf("GET path description = %v", description)
	}
}

func TestDocumentDescribesAFormAsAForm(t *testing.T) {
	routes := []api.Route{{Method: "POST", Pattern: "/new-paste", Access: api.CreateToken, Page: true, Params: []api.Param{{Name: "token"}}}}
	raw, _ := json.Marshal(Document(routes, "https://jp.example", true))
	var document any
	json.Unmarshal(raw, &document)

	post := dig(t, document, "paths", "/new-paste", "post").(map[string]any)
	if post["security"] != nil {
		t.Errorf("form security = %v, want none, because the token is a body field", post["security"])
	}
	if content := dig(t, post, "requestBody", "content").(map[string]any); content["application/json"] != nil {
		t.Error("a form route claims to read JSON")
	}
}

func TestDocumentUsesAParamType(t *testing.T) {
	routes := []api.Route{{Method: "POST", Pattern: "/things", JSON: true, Params: []api.Param{{Name: "count", Type: "integer"}, {Name: "name"}}}}
	raw, _ := json.Marshal(Document(routes, "https://jp.example", false))
	var document any
	json.Unmarshal(raw, &document)
	properties := dig(t, document, "paths", "/things", "post", "requestBody", "content", "application/json", "schema", "properties")
	if count := dig(t, properties, "count", "type"); count != "integer" {
		t.Errorf("count type = %v, want integer", count)
	}
	if name := dig(t, properties, "name", "type"); name != "string" {
		t.Errorf("name type = %v, want string by default", name)
	}
}
