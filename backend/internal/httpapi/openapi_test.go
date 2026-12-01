package httpapi

import (
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"
)

type registeredRoutes map[string]bool

func (routes registeredRoutes) HandleFunc(pattern string, _ func(http.ResponseWriter, *http.Request)) {
	routes[pattern] = true
}

func TestOpenAPIRoutes(t *testing.T) {
	var spec struct {
		Paths map[string]map[string]struct {
			Scopes []string `json:"x-route-scopes"`
		}
	}
	data, err := os.ReadFile("../../docs/openapi.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &spec); err != nil {
		t.Fatal(err)
	}

	actual := map[string]registeredRoutes{"root": {}, "platform": {}, "tenant": {}}
	s := &server{}
	s.healthRoutes(actual["root"])
	s.operations(actual["platform"], true)
	s.tenantRoutes(actual["tenant"])

	for path, methods := range spec.Paths {
		for method, operation := range methods {
			pattern := strings.ToUpper(method) + " " + path
			if len(operation.Scopes) == 0 {
				t.Errorf("missing route scope for %s", pattern)
			}
			for _, scope := range operation.Scopes {
				if !actual[scope][pattern] {
					t.Errorf("undispatched operation in document: %s %s", scope, pattern)
				}
				delete(actual[scope], pattern)
			}
		}
	}
	for scope, routes := range actual {
		for pattern := range routes {
			t.Errorf("missing from OpenAPI: %s %s", scope, pattern)
		}
	}
}
