package providers

import (
	"encoding/json"
	"github.com/gorazana/core/module"
	"testing"
)

func TestAPIOperationsCoverJSONRoutes(t *testing.T) {
	registry := module.New("tenancy")
	registry.APIOperations("tenancy", apiOperations()...)
	routes := []module.APIRoute{
		{Method: "GET", Path: "/api/admin/tenants"},
		{Method: "POST", Path: "/api/admin/tenants"},
		{Method: "GET", Path: "/api/admin/tenants/{id}"},
		{Method: "POST", Path: "/api/admin/tenants/{id}/domains"},
		{Method: "POST", Path: "/api/admin/tenants/{id}/members"},
		{Method: "PATCH", Path: "/api/admin/tenants/{id}/status"},
		{Method: "POST", Path: "/api/admin/tenants/{id}/transfer"},
		{Method: "POST", Path: "/api/admin/tenants/{id}/migrate"},
		{Method: "GET", Path: "/api/admin/tenants/assigned"},
		{Method: "POST", Path: "/api/admin/tenants/selection"},
		{Method: "GET", Path: "/api/workspace"},
	}
	operations, err := registry.APIOperationList()
	if err != nil {
		t.Fatal(err)
	}
	if len(operations) != len(routes) {
		t.Fatalf("operations=%d routes=%d", len(operations), len(routes))
	}
	generated, err := registry.OpenAPI("Fixture", "1", routes)
	if err != nil {
		t.Fatal(err)
	}
	var document map[string]any
	if err := json.Unmarshal(generated, &document); err != nil {
		t.Fatal(err)
	}
	if document["openapi"] != "3.0.3" {
		t.Fatal(document)
	}
}
