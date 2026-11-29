package controllers

import (
	contractshttp "github.com/goravel/framework/contracts/http"
	"net/url"

	corecontracts "github.com/gorazana/core/contracts"
	"github.com/gorazana/core/facades"
	"github.com/gorazana/tenancy/http/props"
)

// tierFacets are the other apps' pages that complete "Tiers & plans": what
// each tier includes and what it costs. Tenancy only links to them; each is
// shown when its app is installed and the operator may open that section.
var tierFacets = []struct{ app, section, label, glyph string }{
	{app: "licensing", section: "tiers", label: "tier_contents", glyph: "results"},
	{app: "billing", section: "plans", label: "tier_prices", glyph: "billing"},
}

// tierContentsMenu links straight to Licensing's existing grants editor.
// Its registered section ability is checked before exposing the link.
func tierContentsMenu(ctx contractshttp.Context, text Text, rows []props.TierRow) {
	registry, err := facades.Resolve[corecontracts.WorkspaceRegistry](corecontracts.WorkspaceRegistryBinding)
	if err != nil {
		return
	}
	app, ok := registry.App("licensing")
	if !ok {
		return
	}
	for _, section := range app.Sections {
		if section.Key != "tiers" || section.Ability == "" || !facades.Gate(ctx).Allows(section.Ability, nil) {
			continue
		}
		for i := range rows {
			contents := props.Action{Label: text("tier_contents", nil), Glyph: "results", Href: section.Href + "?tier=" + url.QueryEscape(rows[i].Code)}
			rows[i].Menu = append([]props.Action{contents}, rows[i].Menu...)
		}
	}
}

// relatedTierLinks resolves tierFacets from the workspace registry.
func relatedTierLinks(ctx contractshttp.Context, text Text) []props.RelatedLink {
	out := []props.RelatedLink{}
	registry, err := facades.Resolve[corecontracts.WorkspaceRegistry](corecontracts.WorkspaceRegistryBinding)
	if err != nil {
		return out
	}
	gate := facades.Gate(ctx)
	for _, facet := range tierFacets {
		app, ok := registry.App(facet.app)
		if !ok {
			continue
		}
		for _, section := range app.Sections {
			if section.Key == facet.section && (section.Ability == "" || gate.Allows(section.Ability, nil)) {
				out = append(out, props.RelatedLink{Label: text(facet.label, nil), Href: section.Href, Glyph: facet.glyph})
			}
		}
	}
	return out
}
