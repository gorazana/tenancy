package controllers

import (
	"bytes"
	"encoding/json"
	"github.com/gorazana/tenancy/domain"
	"github.com/gorazana/tenancy/http/props"
	"testing"
	"time"
)

func TestTenantAPIHandlersPreserveJSONBytes(t *testing.T) {
	at := time.Date(2026, 11, 11, 0, 0, 0, 0, time.UTC)
	for _, tenant := range []domain.Tenant{{}, {ID: 1 << 61, Name: "<Tenant>", Slug: "tenant", Status: domain.StatusActive, Connection: "shared", LicenseEndsAt: &at, Version: 7}} {
		for _, domains := range [][]domain.Domain{nil, {}, {{Host: "tenant.example.test", Primary: true}}} {
			// This is the pre-DTO tenantJSON record, including its embedded field order.
			legacy := struct {
				domain.Tenant
				PrimaryDomain string          `json:"primary_domain"`
				Domains       []domain.Domain `json:"domains"`
			}{Tenant: tenant, Domains: domains}
			if legacy.Domains == nil {
				legacy.Domains = []domain.Domain{}
			}
			legacy.PrimaryDomain, _ = domain.CanonicalHost(domains)
			summaryMap := map[string]any{"id": tenant.ID, "name": tenant.Name, "slug": tenant.Slug, "status": tenant.Status}
			for _, sample := range []struct {
				name          string
				before, after any
			}{
				{"List", map[string]any{"tenants": []any{legacy}}, props.APITenants{Tenants: []props.APITenant{newTenantJSON(tenant, domains)}}},
				{"Create", map[string]any{"tenant": &tenant}, props.APICreatedTenant{Tenant: &tenant}},
				{"Show", map[string]any{"tenant": legacy}, props.APITenantRecord{Tenant: newTenantJSON(tenant, domains)}},
				{"Memberships", map[string]any{"tenants": []map[string]any{summaryMap}}, props.APIMemberships{Tenants: []props.APITenantSummary{summary(&tenant)}}},
				{"Select", map[string]any{"tenant": summaryMap}, props.APISelection{Tenant: summary(&tenant)}},
				{"Current", map[string]any{"tenant": summaryMap}, props.APISelection{Tenant: summary(&tenant)}},
			} {
				t.Run(sample.name, func(t *testing.T) {
					before, err := json.Marshal(sample.before)
					if err != nil {
						t.Fatal(err)
					}
					after, err := json.Marshal(sample.after)
					if err != nil {
						t.Fatal(err)
					}
					if !bytes.Equal(before, after) {
						t.Fatalf("JSON changed\nbefore %s\nafter  %s", before, after)
					}
				})
			}
		}
	}
	for _, sample := range []struct {
		name          string
		before, after any
	}{
		{"ListEmpty", map[string]any{"tenants": []any{}}, props.APITenants{Tenants: []props.APITenant{}}},
		{"MembershipsEmpty", map[string]any{"tenants": []map[string]any{}}, props.APIMemberships{Tenants: []props.APITenantSummary{}}},
	} {
		t.Run(sample.name, func(t *testing.T) {
			before, _ := json.Marshal(sample.before)
			after, _ := json.Marshal(sample.after)
			if !bytes.Equal(before, after) {
				t.Fatalf("%s != %s", before, after)
			}
		})
	}
}
