package controllers

import (
	"fmt"
	"net/url"
	"strings"

	"github.com/gorazana/tenancy/domain"
	"github.com/gorazana/tenancy/http/props"
)

// tierPage lists the tiers matching search. serverLabels names each tier's
// placement server when there are several servers (servers is then non-empty).
func tierPage(text Text, tiers []domain.Tier, search string, servers []props.ServerOption, serverLabels map[string]string, can landlordAbilities) props.TiersPage {
	page := props.TiersPage{Rows: []props.TierRow{}, Related: []props.RelatedLink{}, Search: search, Total: len(tiers), CanCreate: can.CreateTier,
		Columns: []props.Column{{Key: "description", Label: text("description", nil)}, {Key: "status", Label: text("status", nil)}}}
	needle := strings.ToLower(search)
	for _, tier := range tiers {
		if needle != "" && !strings.Contains(strings.ToLower(tier.Code+" "+tier.Name+" "+tier.Description), needle) {
			continue
		}
		row := props.TierRow{Code: tier.Code, Name: tier.Name, Description: tier.Description, Active: tier.Active, Menu: tierMenu(text, tier, can)}
		if len(servers) > 0 {
			row.ServerLabel = serverLabels[tier.Code]
			if row.ServerLabel == "" {
				row.ServerLabel = text("main_server", nil)
			}
		}
		page.Rows = append(page.Rows, row)
	}
	return page
}

func tierMenu(text Text, tier domain.Tier, can landlordAbilities) []props.Action {
	var items []props.Action
	if can.UpdateTier {
		items = append(items, props.Action{Label: text("edit", nil), Glyph: "edit", Href: tierPath + "?edit=" + url.QueryEscape(tier.Code)})
	}
	items = append(items, props.Action{Label: text("tenants_on_this_tier", nil), Glyph: "tenant", Href: tenantsPath + "?tier=" + url.QueryEscape(tier.Code)})
	if can.DeleteTier {
		items = append(items, props.Action{Separator: true, Label: text("delete", nil), Glyph: "delete", Intent: "danger",
			Action: tierPath + "/" + url.PathEscape(tier.Code) + "/delete", Fields: map[string]string{"confirm": "1"},
			Confirm: text("confirm_delete_tier", map[string]any{"name": tier.Name}), ConfirmLabel: text("delete_tier", nil)})
	}
	return items
}

// serverOptions lists placement servers by key and label; connections stay server-side.
func serverOptions(servers []domain.DatabaseServer) []props.ServerOption {
	options := make([]props.ServerOption, 0, len(servers))
	for _, server := range servers {
		options = append(options, props.ServerOption{Key: server.Key, Label: server.Label})
	}
	return options
}

// checked reads a flashed checkbox value.
func checked(value any) bool {
	switch v := value.(type) {
	case bool:
		return v
	default:
		s := strings.ToLower(fmt.Sprint(v))
		return s == "1" || s == "true" || s == "on" || s == "yes"
	}
}
