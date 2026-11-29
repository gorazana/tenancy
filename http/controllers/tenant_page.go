package controllers

import (
	"github.com/gorazana/tenancy/domain"
	"github.com/gorazana/tenancy/http/props"
)

// tenantRowProps is one directory row. shared is the shared store's
// connection: only whether the tenant is isolated reaches the browser, never
// a connection, pending or cleanup name.
func tenantRowProps(tenant domain.Tenant, tierName, shared string, menu []props.Action) props.TenantRow {
	row := props.TenantRow{ID: tenant.ID, Name: tenant.Name, Slug: tenant.Slug, Status: tenant.Status, LicenseStatus: tenant.LicenseStatus,
		TierName: tierName, Isolated: tenant.Connection != shared, PlatformSite: tenant.PlatformSite(), ViewURL: landlordPath(tenant.ID), Menu: menu}
	if row.LicenseStatus == "" {
		row.LicenseStatus = domain.LicenseActive
	}
	if tenant.LicenseEndsAt != nil {
		row.LicenseEndsAt = tenant.LicenseEndsAt.Format("2006-01-02")
	}
	return row
}

// tenantMenu is a row's actions; at keeps the directory's query on drawer links.
// A tenant that is moving offers only View.
func tenantMenu(text Text, tenant domain.Tenant, can landlordAbilities, at func(string) string) []props.Action {
	path := landlordPath(tenant.ID)
	busy := tenant.Status == domain.StatusMoving || tenant.PendingConnection != "" || tenant.CleanupConnection != ""
	items := []props.Action{{Label: text("view", nil), Glyph: "view", Href: path}}
	if busy {
		return items
	}
	if can.Update && tenant.Status != domain.StatusArchived {
		items = append(items, props.Action{Label: text("edit", nil), Glyph: "edit", Href: at(path + "/edit")},
			props.Action{Label: text("profile", nil), Glyph: "profile", Href: tabPath(tenant.ID, "profile")},
			props.Action{Label: text("domains", nil), Glyph: "globe", Href: tabPath(tenant.ID, "domains")})
	}
	if tenant.Status == domain.StatusArchived && can.Update {
		items = append(items, props.Action{Separator: true, Label: text("restore", nil), Glyph: "sync", Action: path + "/restore",
			Confirm: text("confirm_restore", map[string]any{"name": tenant.Name}), ConfirmLabel: text("restore_tenant", nil)})
	} else if tenant.Status != domain.StatusArchived && can.Archive && !tenant.PlatformSite() {
		items = append(items, props.Action{Separator: true, Label: text("archive", nil), Glyph: "archive", Intent: "danger", Action: path + "/archive",
			Fields: map[string]string{"confirm": "1"}, Confirm: text("confirm_archive", map[string]any{"name": tenant.Name}), ConfirmLabel: text("archive_tenant", nil)})
	}
	return items
}
