package requests

import (
	"encoding/json"
	contractshttp "github.com/goravel/framework/contracts/http"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type apiContextBase = contractshttp.Context
type apiContext struct {
	apiContextBase
	request apiRequest
}

func (c apiContext) Request() contractshttp.ContextRequest { return c.request }

type apiRequest struct {
	contractshttp.ContextRequest
	origin *http.Request
}

func (r apiRequest) Origin() *http.Request { return r.origin }
func TestTenantMutationHandlersPreserveRequestDecoding(t *testing.T) {
	for _, handler := range []struct {
		name           string
		target         func() any
		valid, invalid string
	}{
		{"Create", func() any { return &Create{} }, `{"name":"Tenant","slug":"tenant","host":"tenant.example.test","owner_name":"Ada","owner_email":"ada@example.test","operator_id":7}`, `{"operator_id":-1}`},
		{"Domain", func() any { return &Domain{} }, `{"host":"tenant.example.test"}`, `{"host":7}`},
		{"Member", func() any { return &Member{} }, `{"user_id":7}`, `{"user_id":-1}`},
		{"Status", func() any { return &Status{} }, `{"status":"active"}`, `{"status":7}`},
		{"Transfer", func() any { return &Transfer{} }, `{"connection":"isolated"}`, `{"connection":7}`},
		{"Select", func() any { return &Select{} }, `{"tenant_id":7}`, `{"tenant_id":18446744073709551616}`},
	} {
		t.Run(handler.name, func(t *testing.T) {
			for _, sample := range []struct {
				name, body string
				invalid    bool
			}{
				{name: "default", body: `{}`},
				{name: "valid", body: handler.valid},
				{name: "invalid or out of range", body: handler.invalid, invalid: true},
				{name: "unknown field", body: `{"unknown":true}`, invalid: true},
				{name: "absent", invalid: true},
				{name: "malformed", body: `{`, invalid: true},
			} {
				t.Run(sample.name, func(t *testing.T) {
					target := handler.target()
					request := httptest.NewRequest("POST", "/api/admin/tenants", strings.NewReader(sample.body))
					err := Decode(apiContext{request: apiRequest{origin: request}}, target)
					if (err != nil) != sample.invalid {
						t.Fatalf("decode %s: %v", sample.body, err)
					}
					if !sample.invalid {
						var expected any = handler.target()
						if err := json.Unmarshal([]byte(sample.body), expected); err != nil {
							t.Fatal(err)
						}
						a, _ := json.Marshal(target)
						b, _ := json.Marshal(expected)
						if string(a) != string(b) {
							t.Fatalf("%s != %s", a, b)
						}
					}
				})
			}
		})
	}
}

// ADR-23 R62.3: owner_id was renamed operator_id, so that "owner" means only
// the tenant owner to invite; the old field is refused, never reinterpreted.
func TestCreateRefusesTheFormerOwnerIDField(t *testing.T) {
	request := httptest.NewRequest("POST", "/api/admin/tenants", strings.NewReader(`{"name":"Tenant","slug":"tenant","host":"tenant.example.test","owner_id":7}`))
	if err := Decode(apiContext{request: apiRequest{origin: request}}, &Create{}); err == nil {
		t.Fatal("owner_id was accepted")
	}
}
