package spec

import (
	"fmt"
	"testing"
)

func TestParseExcludeFromCLIExtension(t *testing.T) {
	t.Parallel()

	raw := []byte(`{
  "openapi": "3.0.3",
  "info": { "title": "x", "version": "1" },
  "paths": {
    "/public": {
      "get": {
        "operationId": "getPublic",
        "responses": { "200": { "description": "ok" } }
      }
    },
    "/secret": {
      "post": {
        "operationId": "createSecret",
        "x-exclude-from-cli": true,
        "responses": { "200": { "description": "ok" } }
      }
    },
    "/also-secret": {
      "delete": {
        "operationId": "deleteSecret",
        "x-exclude-from-cli": true,
        "responses": { "200": { "description": "ok" } }
      }
    }
  }
}`)

	parsed, err := Parse(raw, "")
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	if len(parsed.Operations) != 3 {
		t.Fatalf("want 3 operations, got %d", len(parsed.Operations))
	}

	byID := make(map[string]*Operation, len(parsed.Operations))
	for _, op := range parsed.Operations {
		byID[op.OperationID] = op
	}

	if byID["getPublic"].Excluded {
		t.Error("getPublic should not be excluded")
	}
	if !byID["createSecret"].Excluded {
		t.Error("createSecret should be excluded (x-exclude-from-cli: true)")
	}
	if !byID["deleteSecret"].Excluded {
		t.Error("deleteSecret should be excluded (x-exclude-from-cli: true)")
	}
}

func TestParseExtractsOperationsAndSchema(t *testing.T) {
	t.Parallel()

	raw := []byte(`{
  "openapi": "3.0.3",
  "info": { "title": "x", "version": "1" },
  "servers": [{ "url": "https://api.example.com" }],
  "paths": {
    "/users/{id}/settings": {
      "patch": {
        "operationId": "updateUserSettings",
        "parameters": [
          { "name": "id", "in": "path", "required": true, "schema": { "type": "string" } },
          { "name": "verbose", "in": "query", "required": true, "schema": { "type": "boolean" } }
        ],
        "requestBody": {
          "required": true,
          "content": {
            "application/json": {
              "schema": {
                "type": "object",
                "required": ["enabled"],
                "properties": { "enabled": { "type": "boolean" } }
              }
            }
          }
        },
        "responses": { "200": { "description": "ok" } }
      }
    }
  }
}`)

	parsed, err := Parse(raw, "https://api.example.com/openapi.json")
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	if parsed.BaseURL != "https://api.example.com" {
		t.Fatalf("BaseURL = %s, want https://api.example.com", parsed.BaseURL)
	}
	if len(parsed.Operations) != 1 {
		t.Fatalf("operations = %d, want 1", len(parsed.Operations))
	}

	op := parsed.Operations[0]
	if op.Method != "PATCH" {
		t.Fatalf("method = %s, want PATCH", op.Method)
	}
	if len(op.PathParamOrder) != 1 || op.PathParamOrder[0] != "id" {
		t.Fatalf("path param order = %v, want [id]", op.PathParamOrder)
	}
	if op.RequestBody == nil || !op.RequestBody.Required {
		t.Fatalf("request body should be required")
	}
	if op.RequestBody.SchemaType != "object" {
		t.Fatalf("schema type = %s, want object", op.RequestBody.SchemaType)
	}
	if len(op.RequestBody.Fields) != 1 {
		t.Fatalf("fields = %d, want 1", len(op.RequestBody.Fields))
	}
	if op.RequestBody.Fields[0].Name != "enabled" || op.RequestBody.Fields[0].Type != "boolean" || !op.RequestBody.Fields[0].Required {
		t.Fatalf("field = %+v, want enabled:boolean required", op.RequestBody.Fields[0])
	}
}

// TestParseResolvesComposedObjectBodyFields covers the WBC-43 bug: FastAPI/Pydantic
// emits optional object fields as `anyOf: [{$ref -> object}, {type: "null"}]` and
// required object fields as a bare `$ref`. Both must resolve to "object" (and arrays
// to "array") so the command builder generates JSON-object flags rather than treating
// them as plain strings.
func TestParseResolvesComposedObjectBodyFields(t *testing.T) {
	t.Parallel()

	raw := []byte(`{
  "openapi": "3.1.0",
  "info": { "title": "x", "version": "1" },
  "servers": [{ "url": "https://api.example.com" }],
  "paths": {
    "/runs": {
      "post": {
        "operationId": "createRun",
        "requestBody": {
          "required": true,
          "content": {
            "application/json": {
              "schema": {
                "type": "object",
                "required": ["runPython"],
                "properties": {
                  "name": { "type": "string" },
                  "runPython": { "anyOf": [ { "$ref": "#/components/schemas/RunPython" }, { "type": "null" } ] },
                  "runJar": { "$ref": "#/components/schemas/RunJar" },
                  "tags": { "anyOf": [ { "type": "array", "items": { "type": "string" } }, { "type": "null" } ] }
                }
              }
            }
          }
        },
        "responses": { "200": { "description": "ok" } }
      }
    }
  },
  "components": {
    "schemas": {
      "RunPython": {
        "type": "object",
        "required": ["uri"],
        "properties": {
          "uri": { "type": "string" },
          "args": { "type": "array", "items": { "type": "string" } }
        }
      },
      "RunJar": {
        "type": "object",
        "required": ["uri"],
        "properties": { "uri": { "type": "string" } }
      }
    }
  }
}`)

	parsed, err := Parse(raw, "")
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	if len(parsed.Operations) != 1 {
		t.Fatalf("operations = %d, want 1", len(parsed.Operations))
	}

	byField := make(map[string]BodyField)
	for _, field := range parsed.Operations[0].RequestBody.Fields {
		byField[field.Name] = field
	}

	cases := map[string]string{
		"name":      "string",
		"runPython": "object",
		"runJar":    "object",
		"tags":      "array",
	}
	for name, wantType := range cases {
		field, ok := byField[name]
		if !ok {
			t.Fatalf("field %q missing from parsed body fields", name)
		}
		if field.Type != wantType {
			t.Errorf("field %q type = %q, want %q", name, field.Type, wantType)
		}
	}
}

// TestParseScalarUnionPrefersFirstConcreteType guards against over-eager
// composition resolution: a `str | int` union must resolve to its first
// concrete alternative ("string"), not skip past it to a stricter type. The
// resolver must only treat "null" (and unresolvable members) as skippable.
func TestParseScalarUnionPrefersFirstConcreteType(t *testing.T) {
	t.Parallel()

	raw := []byte(`{
  "openapi": "3.1.0",
  "info": { "title": "x", "version": "1" },
  "paths": {
    "/things": {
      "post": {
        "operationId": "createThing",
        "requestBody": {
          "required": true,
          "content": {
            "application/json": {
              "schema": {
                "type": "object",
                "properties": {
                  "mode": { "anyOf": [ { "type": "string" }, { "type": "integer" } ] }
                }
              }
            }
          }
        },
        "responses": { "200": { "description": "ok" } }
      }
    }
  }
}`)

	parsed, err := Parse(raw, "")
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}

	var mode *BodyField
	for i := range parsed.Operations[0].RequestBody.Fields {
		if parsed.Operations[0].RequestBody.Fields[i].Name == "mode" {
			mode = &parsed.Operations[0].RequestBody.Fields[i]
		}
	}
	if mode == nil {
		t.Fatal("field \"mode\" missing from parsed body fields")
	}
	if mode.Type != "string" {
		t.Errorf("field \"mode\" type = %q, want \"string\"", mode.Type)
	}
}

func TestParseDropsOperationPathsThatNameAHost(t *testing.T) {
	t.Parallel()

	raw := []byte(`{
  "openapi": "3.0.3",
  "info": { "title": "x", "version": "1" },
  "paths": {
    "/x": { "get": { "operationId": "local", "responses": { "200": { "description": "ok" } } } },
    "//evil.example/x": { "get": { "operationId": "protocolRelative", "responses": { "200": { "description": "ok" } } } },
    "https://evil.example/x": { "get": { "operationId": "absolute", "responses": { "200": { "description": "ok" } } } },
    "x": { "get": { "operationId": "noLeadingSlash", "responses": { "200": { "description": "ok" } } } }
  }
}`)

	parsed, err := Parse(raw, "https://api.cloud.wherobots.com/openapi.json")
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	if len(parsed.Operations) != 1 || parsed.Operations[0].OperationID != "local" {
		ids := make([]string, 0, len(parsed.Operations))
		for _, op := range parsed.Operations {
			ids = append(ids, op.OperationID)
		}
		t.Fatalf("operations = %v, want only [local]", ids)
	}
}

func TestParseBaseURLIsPinnedToConfiguredHost(t *testing.T) {
	t.Parallel()

	const specURL = "https://api.cloud.wherobots.com/openapi.json"
	tests := []struct {
		name     string
		servers  string
		openAPI  string
		wantBase string
	}{
		{name: "matching server", servers: `[{"url":"https://api.cloud.wherobots.com"}]`, openAPI: specURL, wantBase: "https://api.cloud.wherobots.com"},
		{name: "matching server with path", servers: `[{"url":"https://api.cloud.wherobots.com/v2/"}]`, openAPI: specURL, wantBase: "https://api.cloud.wherobots.com/v2"},
		{name: "relative server", servers: `[{"url":"/v2"}]`, openAPI: specURL, wantBase: "https://api.cloud.wherobots.com/v2"},
		{name: "host differs only in case", servers: `[{"url":"HTTPS://API.cloud.wherobots.com/v2"}]`, openAPI: specURL, wantBase: "https://api.cloud.wherobots.com/v2"},
		{name: "query and fragment dropped", servers: `[{"url":"https://api.cloud.wherobots.com/v2?x=1#frag"}]`, openAPI: specURL, wantBase: "https://api.cloud.wherobots.com/v2"},
		{name: "unresolved server variable", servers: `[{"url":"https://{region}.attacker.example"}]`, openAPI: specURL, wantBase: "https://api.cloud.wherobots.com"},
		{name: "ipv6 matching", servers: `[{"url":"http://[::1]:8080/v2"}]`, openAPI: "http://[::1]:8080/openapi.json", wantBase: "http://[::1]:8080/v2"},
		{name: "ipv6 other port", servers: `[{"url":"http://[::1]:9090"}]`, openAPI: "http://[::1]:8080/openapi.json", wantBase: "http://[::1]:8080"},
		{name: "foreign host", servers: `[{"url":"https://attacker.example"}]`, openAPI: specURL, wantBase: "https://api.cloud.wherobots.com"},
		{name: "plain http downgrade", servers: `[{"url":"http://api.cloud.wherobots.com"}]`, openAPI: specURL, wantBase: "https://api.cloud.wherobots.com"},
		{name: "different port", servers: `[{"url":"https://api.cloud.wherobots.com:8443"}]`, openAPI: specURL, wantBase: "https://api.cloud.wherobots.com"},
		{name: "userinfo host confusion", servers: `[{"url":"https://api.cloud.wherobots.com@attacker.example"}]`, openAPI: specURL, wantBase: "https://api.cloud.wherobots.com"},
		{name: "userinfo on matching host", servers: `[{"url":"https://u:p@api.cloud.wherobots.com"}]`, openAPI: specURL, wantBase: "https://api.cloud.wherobots.com"},
		{name: "protocol-relative foreign host", servers: `[{"url":"//attacker.example"}]`, openAPI: specURL, wantBase: "https://api.cloud.wherobots.com"},
		{name: "no servers", servers: `[]`, openAPI: "https://api.staging.wherobots.com/v1/openapi.json", wantBase: "https://api.staging.wherobots.com"},
		{name: "explicit local http override", servers: `[{"url":"http://localhost:8080"}]`, openAPI: "http://localhost:8080/openapi.json", wantBase: "http://localhost:8080"},
		{name: "no configured spec URL", servers: `[{"url":"https://attacker.example"}]`, openAPI: "", wantBase: ""},
		{name: "configured userinfo kept", servers: `[]`, openAPI: "https://u:p@api.cloud.wherobots.com/openapi.json", wantBase: "https://u:p@api.cloud.wherobots.com"},
		{name: "configured userinfo with relative server", servers: `[{"url":"/v2"}]`, openAPI: "https://u:p@api.cloud.wherobots.com/openapi.json", wantBase: "https://u:p@api.cloud.wherobots.com/v2"},
		{name: "configured userinfo with matching server", servers: `[{"url":"https://api.cloud.wherobots.com/v2"}]`, openAPI: "https://u:p@api.cloud.wherobots.com/openapi.json", wantBase: "https://u:p@api.cloud.wherobots.com/v2"},
		{name: "spec userinfo does not replace configured", servers: `[{"url":"https://x:y@api.cloud.wherobots.com/v2"}]`, openAPI: "https://u:p@api.cloud.wherobots.com/openapi.json", wantBase: "https://u:p@api.cloud.wherobots.com"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			raw := []byte(fmt.Sprintf(`{"openapi":"3.0.3","info":{"title":"x","version":"1"},"servers":%s,"paths":{}}`, tt.servers))
			parsed, err := Parse(raw, tt.openAPI)
			if err != nil {
				t.Fatalf("Parse() error = %v", err)
			}
			if parsed.BaseURL != tt.wantBase {
				t.Fatalf("BaseURL = %q, want %q", parsed.BaseURL, tt.wantBase)
			}
		})
	}
}
