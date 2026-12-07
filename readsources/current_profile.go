// Package readsources exposes only the current tenant's public-facing profile.
// It never lists tenants or accepts a caller-selected tenant identity.
package readsources

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"

	coreauthz "github.com/gorazana/core/authz"
	corecontracts "github.com/gorazana/core/contracts"
	kernelscope "github.com/gorazana/core/kernel/scope"
	"github.com/gorazana/core/kernel/subject"
	"github.com/gorazana/core/readsource"
	"github.com/gorazana/tenancy/domain"
	"github.com/gorazana/tenancy/usecases"
)

const SourceID = "tenancy.current_profile"
const SchemaID = "tenancy.current_profile.record"
const SchemaVersion = 1
const profileAbility = "tenancy.profile.view"
const currentRef = "current"
const logoRef = "current-logo"

func labels(en, fr string) map[string]string { return map[string]string{"en": en, "fr": fr} }

// CurrentProfile is a one-record read source scoped by trusted host resolution.
// Admin is used only with the tenant ID derived from that scope. It
// authorises the actor already in scope, never another one (ADR-23 R59.8.4).
type CurrentProfile struct {
	Admin *usecases.Administration
	// Allows answers a permission for the actor in ctx's scope; nil means
	// core authz.Allows.
	Allows func(ctx context.Context, permission string, refs ...subject.Ref) (bool, error)
}

var _ corecontracts.ReadSource = (*CurrentProfile)(nil)
var _ corecontracts.SourceMedia = (*CurrentProfile)(nil)
var _ corecontracts.DocumentProfileProvider = (*CurrentProfile)(nil)

func (s *CurrentProfile) Schema() corecontracts.ReadSourceSchema {
	return corecontracts.ReadSourceSchema{
		SourceID: SourceID, Owner: "tenancy", Ability: profileAbility, MaxBatch: 1,
		Capabilities: []string{corecontracts.DataCapabilityScalar, corecontracts.DataCapabilityMedia},
		DataSchema: corecontracts.DataSchema{ID: SchemaID, Version: SchemaVersion, Labels: labels("Current workspace profile", "Profil de l’espace actuel"), Fields: []corecontracts.DataField{
			{ID: "name", Key: "name", Labels: labels("Workspace name", "Nom de l’espace"), Type: corecontracts.DataType{Kind: corecontracts.DataStringKind}, Required: true},
			{ID: "contact", Key: "contact", Labels: labels("Contact", "Contact"), Type: corecontracts.DataType{Kind: corecontracts.DataStringKind}},
			{ID: "motto", Key: "motto", Labels: labels("Motto", "Devise"), Type: corecontracts.DataType{Kind: corecontracts.DataStringKind}},
			{ID: "phone", Key: "phone", Labels: labels("Phone", "Téléphone"), Type: corecontracts.DataType{Kind: corecontracts.DataStringKind}},
			{ID: "email", Key: "email", Labels: labels("Email", "E-mail"), Type: corecontracts.DataType{Kind: corecontracts.DataStringKind, Semantic: "common.email.v1"}},
			{ID: "website", Key: "website", Labels: labels("Website", "Site web"), Type: corecontracts.DataType{Kind: corecontracts.DataStringKind}},
			{ID: "address", Key: "address", Labels: labels("Address", "Adresse"), Type: corecontracts.DataType{Kind: corecontracts.DataStringKind}},
			{ID: "city", Key: "city", Labels: labels("City", "Ville"), Type: corecontracts.DataType{Kind: corecontracts.DataStringKind}},
			{ID: "region", Key: "region", Labels: labels("Region", "Région"), Type: corecontracts.DataType{Kind: corecontracts.DataStringKind}},
			{ID: "postal_code", Key: "postal_code", Labels: labels("Postal code", "Code postal"), Type: corecontracts.DataType{Kind: corecontracts.DataStringKind}},
			{ID: "country", Key: "country", Labels: labels("Country", "Pays"), Type: corecontracts.DataType{Kind: corecontracts.DataStringKind}},
			{ID: "logo", Key: "logo", Labels: labels("Logo", "Logo"), Type: corecontracts.DataType{Kind: corecontracts.DataMediaKind}},
		}},
	}
}

func (s *CurrentProfile) authorize(ctx context.Context, actor corecontracts.ReadActor) (kernelscope.Scope, error) {
	scope := kernelscope.From(ctx)
	if scope.Tenant == 0 || !readsource.InScope(ctx, actor) {
		return kernelscope.Scope{}, corecontracts.ErrReadAccessDenied
	}
	allows := s.Allows
	if allows == nil {
		allows = coreauthz.Allows
	}
	// The actor in scope is asked on the unchanged ctx (no substitution).
	allowed, err := allows(ctx, profileAbility)
	if err != nil {
		return kernelscope.Scope{}, err
	}
	if !allowed {
		return kernelscope.Scope{}, corecontracts.ErrReadAccessDenied
	}
	return scope, nil
}

func (s *CurrentProfile) record(ctx context.Context, scope kernelscope.Scope, fields []string) (corecontracts.ReadRecord, error) {
	details, err := s.Admin.Get(ctx, uint(scope.Tenant))
	if err != nil {
		return corecontracts.ReadRecord{}, readError(err)
	}
	profile, err := (usecases.SelfProfile{Profiles: s.Admin}).Read(ctx)
	if err != nil {
		return corecontracts.ReadRecord{}, readError(err)
	}
	values := map[string]string{"name": details.Tenant.Name, "contact": profile.Contact, "motto": profile.Motto, "phone": profile.Phone, "email": profile.Email, "website": profile.Website, "address": profile.Address, "city": profile.City, "region": profile.Region, "postal_code": profile.PostalCode, "country": profile.Country}
	if profile.HasLogo() {
		values["logo"] = logoRef
	}
	out := corecontracts.ReadRecord{Ref: currentRef, Label: details.Tenant.Name, Values: map[string]corecontracts.DataValue{}}
	for _, key := range fields {
		if value, ok := values[key]; ok && value != "" {
			out.Values[key] = corecontracts.DataString(value)
		}
	}
	return out, nil
}

func readError(err error) error {
	if errors.Is(err, domain.ErrForbidden) {
		return corecontracts.ErrReadAccessDenied
	}
	if errors.Is(err, domain.ErrNotFound) {
		return corecontracts.ErrReadRecordNotFound
	}
	return err
}

func (s *CurrentProfile) Search(ctx context.Context, actor corecontracts.ReadActor, query corecontracts.ReadQuery) (corecontracts.ReadPage, error) {
	scope, err := s.authorize(ctx, actor)
	if err != nil {
		return corecontracts.ReadPage{}, err
	}
	if len(query.Filters) > 0 {
		return corecontracts.ReadPage{}, corecontracts.ErrReadUnsupported
	}
	record, err := s.record(ctx, scope, query.Fields)
	if err != nil {
		return corecontracts.ReadPage{}, err
	}
	if search := strings.ToLower(strings.TrimSpace(query.Search)); search != "" && !strings.Contains(strings.ToLower(record.Label), search) {
		return corecontracts.ReadPage{}, nil
	}
	if query.Page > 1 {
		return corecontracts.ReadPage{Total: 1}, nil
	}
	return corecontracts.ReadPage{Total: 1, Records: []corecontracts.ReadRecord{record}}, nil
}

func (s *CurrentProfile) Resolve(ctx context.Context, actor corecontracts.ReadActor, refs, fields []string) ([]corecontracts.ReadRecord, error) {
	scope, err := s.authorize(ctx, actor)
	if err != nil {
		return nil, err
	}
	if len(refs) > 1 {
		return nil, corecontracts.ErrReadUnsupported
	}
	if len(refs) == 0 {
		return nil, nil
	}
	if refs[0] != currentRef {
		return nil, corecontracts.ErrReadRecordNotFound
	}
	record, err := s.record(ctx, scope, fields)
	if err != nil {
		return nil, err
	}
	return []corecontracts.ReadRecord{record}, nil
}

func (s *CurrentProfile) OpenMedia(ctx context.Context, actor corecontracts.ReadActor, ref string) (io.ReadCloser, string, error) {
	scope, err := s.authorize(ctx, actor)
	if err != nil {
		return nil, "", err
	}
	if ref != logoRef {
		return nil, "", corecontracts.ErrReadMediaUnavailable
	}
	data, mime, err := s.Admin.Logo(ctx, uint(scope.Tenant))
	if errors.Is(err, domain.ErrNotFound) {
		return nil, "", corecontracts.ErrReadMediaUnavailable
	}
	if err != nil {
		return nil, "", readError(err)
	}
	return io.NopCloser(bytes.NewReader(data)), mime, nil
}
