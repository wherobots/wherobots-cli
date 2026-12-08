package executor

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"wherobots/cli/internal/spec"
)

func TestRenderCurlIsDeterministicAndMasksToken(t *testing.T) {
	t.Parallel()

	req, err := http.NewRequest(http.MethodPatch, "https://api.example.com/users/42?expand=true", nil)
	if err != nil {
		t.Fatalf("NewRequest() error = %v", err)
	}
	req.Header.Set("x-api-key", "secret-value")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/json")

	out := RenderCurl(req, `{"enabled":true}`)
	expected := "curl -X PATCH 'https://api.example.com/users/42?expand=true' -H 'Accept: application/json' -H 'Content-Type: application/json' -H 'X-Api-Key: $WHEROBOTS_API_KEY' --data-raw '{\"enabled\":true}'"
	if out != expected {
		t.Fatalf("RenderCurl() = %q\nwant = %q", out, expected)
	}
}

func TestRenderCurlMasksBearerToken(t *testing.T) {
	t.Parallel()

	req, err := http.NewRequest(http.MethodGet, "https://api.example.com/users/me", nil)
	if err != nil {
		t.Fatalf("NewRequest() error = %v", err)
	}
	req.Header.Set("Authorization", "Bearer eyJhbGciOi.secret.payload")
	req.Header.Set("Accept", "application/json")

	out := RenderCurl(req, "")
	expected := "curl -X GET 'https://api.example.com/users/me' -H 'Accept: application/json' -H 'Authorization: Bearer <access-token>'"
	if out != expected {
		t.Fatalf("RenderCurl() = %q\nwant = %q", out, expected)
	}
}

func TestRenderCurlOmitsConfiguredBasicAuth(t *testing.T) {
	t.Parallel()

	raw := []byte(`{"openapi":"3.0.3","info":{"title":"x","version":"1"},"servers":[{"url":"http://api.example.com"}],"paths":{"/x":{"get":{"responses":{"200":{"description":"ok"}}}}}}`)
	runtimeSpec, err := spec.Parse(raw, "http://u:proxy-secret@api.example.com/openapi.json")
	if err != nil {
		t.Fatalf("Parse() error = %v", err)
	}
	req, err := BuildRequest(context.Background(), apiKeyCreds("abc123"), runtimeSpec, runtimeSpec.Operations[0], nil, nil, "")
	if err != nil {
		t.Fatalf("BuildRequest() error = %v", err)
	}

	out := RenderCurl(req, "")
	if strings.Contains(out, "proxy-secret") || strings.Contains(out, "u@") {
		t.Fatalf("RenderCurl() leaked URL credentials: %s", out)
	}
	if !strings.Contains(out, "'http://api.example.com/x'") {
		t.Fatalf("RenderCurl() = %q, want URL http://api.example.com/x", out)
	}
	if pass, ok := req.URL.User.Password(); req.URL.User.Username() != "u" || !ok || pass != "proxy-secret" {
		t.Fatal("RenderCurl() must not strip credentials from the request itself")
	}
}
