package usecases

import (
	"context"
	"errors"
	"fmt"

	"net/mail"

	"strings"
	"time"

	"github.com/google/uuid"
	corecontracts "github.com/gorazana/core/contracts"
	"github.com/gorazana/core/contracts/security"
	coredomain "github.com/gorazana/core/domain"
	"github.com/gorazana/core/kernel/errs"
	kernelscope "github.com/gorazana/core/kernel/scope"
	"github.com/gorazana/core/support/media"
	"github.com/gorazana/tenancy/contracts"
	"github.com/gorazana/tenancy/domain"
)

// Aliases keep HTTP consumers independent of the persistence port's location.
type TenantInput = contracts.TenantInput
type TenantQuery = contracts.TenantQuery
type TenantPage = contracts.TenantPage
type TenantDetails = contracts.TenantDetails
type TierInput = contracts.TierInput

type Administration struct {
	Recorder
	repo     contracts.AdministrationRepository
	manage   *Manage
	locks    contracts.Locks
	profiles contracts.ProfileRepository
	logos    contracts.LogoFiles
	owners   *OwnerInvitation
	// landlord are the installation hosts a tenant may not take.
	landlord map[string]bool
	// hostAdded is told about the host Create saved (PERF-F15d).
	hostAdded func(host string)
}

// SetOwners makes Create invite the owner named in its input and serves
// the people tab's owner actions.
func (a *Administration) SetOwners(owners *OwnerInvitation) { a.owners = owners }

// Owners is the people tab's owner use case (ADR-23 R62.4). Without one,
// every action answers errs.Unsupported (tenancy.accounts.unbound).
func (a *Administration) Owners() *OwnerInvitation {
	if a.owners == nil {
		return NewOwnerInvitation(nil, nil, a.locks, nil)
	}
	return a.owners
}

// SetProfiles enables tenant profiles and logos.
func (a *Administration) SetProfiles(profiles contracts.ProfileRepository, logos contracts.LogoFiles) {
	a.profiles, a.logos = profiles, logos
}

// ErrProfilesUnavailable means profile storage was not configured.
var ErrProfilesUnavailable = errors.New("tenant profiles are not configured")

// ProfileError carries field errors for the profile form.
type ProfileError struct{ Fields map[string]string }

func (e *ProfileError) Error() string { return "invalid tenant profile" }

// Profile returns the tenant's optional profile (empty when none was saved).
func (a *Administration) Profile(ctx context.Context, id uint) (domain.Profile, error) {
	if a.profiles == nil {
		return domain.Profile{}, ErrProfilesUnavailable
	}
	if _, err := a.repo.TenantDetails(ctx, id); err != nil {
		return domain.Profile{}, err
	}
	return a.profiles.Profile(ctx, id)
}

// SaveProfile validates and stores the profile details, keeping the logo.
func (a *Administration) SaveProfile(ctx context.Context, id uint, in domain.Profile) (domain.Profile, error) {
	current, err := a.Profile(ctx, id)
	if err != nil {
		return in, err
	}
	in, fields := in.Normalize()
	if len(fields) > 0 {
		return in, &ProfileError{Fields: fields}
	}
	in.LogoPath = current.LogoPath
	var changes []corecontracts.AuditChange
	for _, f := range []struct {
		name          string
		before, after string
	}{{"contact", current.Contact, in.Contact}, {"motto", current.Motto, in.Motto}, {"phone", current.Phone, in.Phone}, {"email", current.Email, in.Email},
		{"website", current.Website, in.Website}, {"address", current.Address, in.Address}, {"city", current.City, in.City}, {"region", current.Region, in.Region},
		{"postal_code", current.PostalCode, in.PostalCode}, {"country", current.Country, in.Country}} {
		if f.before != f.after {
			changes = append(changes, corecontracts.AuditChange{Field: f.name, Before: f.before, After: f.after})
		}
	}
	return in, a.done(ctx, "tenant.profile_saved", "tenant", id, "", a.profiles.SaveProfile(ctx, id, in), changes, nil)
}

// SetLogo stores a PNG or JPEG logo of at most MaxLogoBytes, re-encoded so
// that metadata and trailing data are dropped (SEC-017), replacing any
// previous one.
func (a *Administration) SetLogo(ctx context.Context, id uint, data []byte) error {
	return a.done(ctx, "tenant.logo_changed", "tenant", id, "", a.setLogo(ctx, id, data), nil, map[string]string{"logo": "replaced"})
}

func (a *Administration) setLogo(ctx context.Context, id uint, data []byte) error {
	current, err := a.Profile(ctx, id)
	if err != nil {
		return err
	}
	if len(data) == 0 || len(data) > domain.MaxLogoBytes {
		return &ProfileError{Fields: map[string]string{"logo": "Choose an image of up to 2 MB."}}
	}
	extension, kind, ok := domain.LogoType(data)
	if !ok {
		return &ProfileError{Fields: map[string]string{"logo": "Use a PNG or JPEG image."}}
	}
	data, err = media.Sanitize(data, kind)
	if err != nil {
		return &ProfileError{Fields: map[string]string{"logo": "Use a PNG or JPEG image."}}
	}
	path, err := a.logos.Save(id, data, extension)
	if err != nil {
		return err
	}
	if err := a.profiles.SetLogo(ctx, id, path); err != nil {
		_ = a.logos.Remove(path)
		return err
	}
	if current.LogoPath != "" && current.LogoPath != path {
		_ = a.logos.Remove(current.LogoPath)
	}
	return nil
}

// RemoveLogo deletes the tenant's logo.
func (a *Administration) RemoveLogo(ctx context.Context, id uint) error {
	return a.done(ctx, "tenant.logo_changed", "tenant", id, "", a.removeLogo(ctx, id), nil, map[string]string{"logo": "removed"})
}

func (a *Administration) removeLogo(ctx context.Context, id uint) error {
	current, err := a.Profile(ctx, id)
	if err != nil || current.LogoPath == "" {
		return err
	}
	if err := a.profiles.SetLogo(ctx, id, ""); err != nil {
		return err
	}
	return a.logos.Remove(current.LogoPath)
}

// Logo returns the logo bytes and media type, or domain.ErrNotFound.
func (a *Administration) Logo(ctx context.Context, id uint) ([]byte, string, error) {
	data, mime, _, err := a.VersionedLogo(ctx, id)
	return data, mime, err
}

// VersionedLogo is Logo plus the stored logo's version
// (domain.Profile.LogoVersion), which versioned public URLs carry.
func (a *Administration) VersionedLogo(ctx context.Context, id uint) ([]byte, string, string, error) {
	current, err := a.Profile(ctx, id)
	if err != nil {
		return nil, "", "", err
	}
	if current.LogoPath == "" {
		return nil, "", "", domain.ErrNotFound
	}
	data, err := a.logos.Read(current.LogoPath)
	if err != nil {
		return nil, "", "", err
	}
	_, mime, ok := domain.LogoType(data)
	if !ok {
		return nil, "", "", domain.ErrNotFound
	}
	return data, mime, current.LogoVersion(), nil
}

func NewAdministration(repo contracts.AdministrationRepository, manage *Manage, locks contracts.Locks) *Administration {
	return &Administration{repo: repo, manage: manage, locks: locks}
}
func (a *Administration) List(ctx context.Context, q TenantQuery) (TenantPage, error) {
	if q.Page < 1 {
		q.Page = 1
	}
	if q.PerPage < 1 {
		q.PerPage = 25
	}
	if q.PerPage > 100 {
		q.PerPage = 100
	}
	q.Search = strings.TrimSpace(q.Search)
	return a.repo.SearchTenants(ctx, q)
}
func (a *Administration) Get(ctx context.Context, id uint) (TenantDetails, error) {
	details, err := a.repo.TenantDetails(ctx, id)
	if err != nil {
		return details, err
	}
	if claims, ok := a.repo.(contracts.RestoreClaims); ok {
		operation, claimErr := claims.RestoreClaim(ctx, id)
		if claimErr != nil {
			return details, claimErr
		}
		details.Restoring = operation != ""
	}
	return details, nil
}
func (a *Administration) normalize(ctx context.Context, in TenantInput) (TenantInput, error) {
	in.Name = coredomain.CleanName(in.Name)
	slug, err := domain.NormalizeSlug(in.Slug)
	in.Slug = slug
	if err != nil || in.Name == "" || len(in.Name) > 200 {
		return in, domain.ErrInvalid
	}
	if in.LicenseStatus == "" {
		in.LicenseStatus = domain.LicenseActive
	}
	switch in.LicenseStatus {
	case domain.LicenseActive, domain.LicenseTrial, domain.LicenseSuspended, domain.LicenseExpired:
	default:
		return in, domain.ErrInvalid
	}
	if in.LicenseDuration != nil {
		if in.LicenseStartsAt == nil {
			return in, domain.ErrInvalid
		}
		end, err := in.LicenseDuration.End(*in.LicenseStartsAt)
		if err != nil {
			return in, err
		}
		in.LicenseEndsAt = &end
	}
	if in.LicenseStartsAt != nil && in.LicenseEndsAt != nil && !in.LicenseStartsAt.Before(*in.LicenseEndsAt) {
		return in, domain.ErrInvalid
	}
	if in.TierCode != "" {
		tiers, err := a.repo.Tiers(ctx)
		if err != nil {
			return in, err
		}
		found := false
		for _, t := range tiers {
			if t.Code == in.TierCode {
				found = true
			}
		}
		if !found {
			return in, domain.ErrInvalid
		}
	}
	return in, nil
}

// Owner invitation statuses of Create (ADR-23 R62.3).
const (
	OwnerNone    = "none"     // no owner was named
	OwnerMailed  = "mailed"   // invited; the provider emailed the link
	OwnerLink    = "link"     // invited; no email was sent, the link is shown once
	OwnerNotSent = "not_sent" // the tenant stays without an invitation; Reason says why
)

// OwnerOutcome reports the owner invitation of Create. Link is set for
// OwnerMailed and OwnerLink; it is shown once to the creator and never
// stored, logged or audited.
type OwnerOutcome struct {
	Status string
	Link   *security.Link
	// Reason is the error code for OwnerNotSent (tenancy.accounts.unbound,
	// or the provider's Unsupported, Conflict, Invalid or Unavailable code).
	Reason string
	// Unsupported is set for OwnerNotSent when no identity provider that
	// can invite answered (accounts unbound or errs.Unsupported).
	Unsupported bool
}

// SetLandlordHosts names the installation (landlord) hosts that a tenant
// may not take as its web address.
func (a *Administration) SetLandlordHosts(hosts map[string]bool) { a.landlord = hosts }

// SetHostAdded registers the callback Create calls with the host it saved
// (Resolve.ForgetHost, PERF-F15d).
func (a *Administration) SetHostAdded(fn func(host string)) { a.hostAdded = fn }

// invalidField is domain.ErrInvalid for one input field.
func invalidField(path string) error {
	return errs.Wrap(domain.ErrInvalid, errs.Invalid, "tenancy.tenant.invalid").With(errs.Field{Path: path, Code: "tenancy.tenant.invalid_" + path})
}

// hostTaken is domain.ErrHostTaken as errs.Conflict tenancy.host.taken.
func hostTaken() error {
	return errs.Wrap(domain.ErrHostTaken, errs.Conflict, "tenancy.host.taken").With(errs.Field{Path: "host", Code: "tenancy.host.taken"})
}

// creation validates what only creation reads (ADR-23 R62.3): the web
// address and the owner to invite. Nothing is written.
func (a *Administration) creation(ctx context.Context, in TenantInput) (TenantInput, error) {
	in.Host = strings.TrimSpace(in.Host)
	in.OwnerEmail = strings.TrimSpace(in.OwnerEmail)
	in.OwnerName = coredomain.CleanName(in.OwnerName)
	if in.Purpose != "" {
		// The platform site is served on the landlord hosts and has no
		// tenant accounts.
		if in.Host != "" {
			return in, invalidField("host")
		}
		if in.OwnerEmail != "" || in.OwnerName != "" {
			return in, invalidField("owner_email")
		}
		return in, nil
	}
	host, err := domain.NormalizeHost(in.Host)
	if err != nil || a.landlord[host] {
		return in, invalidField("host")
	}
	in.Host = host
	if in.OwnerEmail != "" {
		address, err := mail.ParseAddress(in.OwnerEmail)
		if err != nil || address.Address != in.OwnerEmail || len(in.OwnerEmail) > 254 {
			return in, invalidField("owner_email")
		}
		if in.OwnerName == "" || len([]rune(in.OwnerName)) > 200 {
			return in, invalidField("owner_name")
		}
	} else if in.OwnerName != "" {
		return in, invalidField("owner_email")
	}
	if existing, err := a.manage.tenants.FindByHost(ctx, host); err == nil && existing != nil {
		return in, hostTaken()
	} else if err != nil && !errors.Is(err, domain.ErrNotFound) {
		return in, err
	}
	return in, nil
}

// Create is the only tenant-creation use case (ADR-23 R62.3). It validates
// everything first, then, under the tier-catalogue lock, saves the tenant
// and its primary domain in one transaction. Under the new tenant's
// exclusive lock, taken before the catalogue lock is released, it syncs the
// tenant's permission catalogue and invites the owner named in the input.
// The tenant stays once saved: the owner invitation's answer is reported in
// OwnerOutcome, and a catalogue that could not be synced is
// ErrPermissionsNotInstalled with the tenant.
func (a *Administration) Create(ctx context.Context, in TenantInput) (*domain.Tenant, OwnerOutcome, error) {
	outcome := OwnerOutcome{Status: OwnerNone}
	if a.manage.SingleDeployment && ctx.Value(singleProvisionKey{}) != true {
		return nil, outcome, domain.ErrForbidden
	}
	tenant, in, outcome, err := a.create(ctx, in)
	if tenant == nil {
		// Nothing was saved: the refusal is audited as the attempt it was.
		return nil, outcome, a.done(ctx, "tenant.created", "tenant", uint(0), in.Name, err, after(createdFields(in, in.Slug)), nil)
	}
	if auditErr := a.done(ctx, "tenant.created", "tenant", tenant.ID, in.Name, nil, after(createdFields(in, tenant.Slug)), nil); auditErr != nil && err == nil {
		err = auditErr
	}
	if in.OwnerEmail != "" {
		var link security.Link
		var inviteErr error
		if outcome.Link != nil {
			link = *outcome.Link
		} else {
			inviteErr = errors.New(outcome.Reason)
		}
		a.owners.audit(ctx, "owner.invited", tenant.ID, link, security.LinkInvitation, inviteErr)
	}
	return tenant, outcome, err
}

func createdFields(in TenantInput, slug string) map[string]any {
	fields := map[string]any{"name": in.Name, "slug": slug, "tier": in.TierCode, "license_status": in.LicenseStatus}
	if in.Host != "" {
		fields["host"] = in.Host
	}
	if in.Purpose != "" {
		fields["purpose"] = in.Purpose
	}
	return fields
}

// create holds the locks of Create; Create writes the audit once they are
// released (ADR-23 R62.3 step 4).
func (a *Administration) create(ctx context.Context, in TenantInput) (*domain.Tenant, TenantInput, OwnerOutcome, error) {
	outcome := OwnerOutcome{Status: OwnerNone}
	ctx, release, err := a.locks.Acquire(ctx, "tenancy:tier-catalogue", true)
	if err != nil {
		return nil, in, outcome, err
	}
	defer release()
	if in, err = a.normalize(ctx, in); err != nil {
		return nil, in, outcome, err
	}
	if in, err = a.creation(ctx, in); err != nil {
		return nil, in, outcome, err
	}
	if err = creator(ctx, in.OperatorID); err != nil {
		return nil, in, outcome, err
	}
	connection := a.manage.storage.SharedConnection()
	if err = a.manage.storage.Prepare(ctx, connection); err != nil {
		return nil, in, outcome, err
	}
	tenant, err := a.repo.CreateTenant(ctx, in, connection)
	if in.Host != "" && a.hostAdded != nil {
		// Also after a failure: dropping a cached miss is harmless.
		a.hostAdded(in.Host)
	}
	if errors.Is(err, domain.ErrHostTaken) {
		return nil, in, outcome, hostTaken()
	}
	if err != nil || tenant == nil {
		return nil, in, outcome, err
	}
	// The new tenant's exclusive lock is taken before the catalogue lock is
	// released, so no request enters it before its catalogue and owner are
	// in place (EnterHost takes the shared lock).
	locked, unlock, err := a.locks.Acquire(ctx, lockKey(tenant.ID), true)
	if err != nil {
		if in.OwnerEmail != "" {
			outcome = notSent(err)
		}
		return tenant, in, outcome, fmt.Errorf("%w: %v", ErrPermissionsNotInstalled, err)
	}
	defer unlock()
	installed := a.manage.permissions.locked(locked, tenant)
	if installed != nil {
		installed = fmt.Errorf("%w: %v", ErrPermissionsNotInstalled, installed)
	}
	if in.OwnerEmail != "" {
		outcome = a.inviteOwner(locked, tenant, in)
	}
	return tenant, in, outcome, installed
}

// inviteOwner invites the owner named at creation under the new tenant's
// exclusive lock (ADR-23 R62.3 step 3b). The tenant stays whatever the
// answer.
func (a *Administration) inviteOwner(ctx context.Context, tenant *domain.Tenant, in TenantInput) OwnerOutcome {
	if a.owners == nil {
		return notSent(errAccountsUnbound())
	}
	link, err := a.owners.inviteLocked(ctx, tenant, in.OwnerName, in.OwnerEmail)
	if err != nil {
		return notSent(err)
	}
	status := OwnerLink
	if link.Mailed {
		status = OwnerMailed
	}
	return OwnerOutcome{Status: status, Link: &link}
}

// notSent reports an invitation that was not sent with the error's code.
func notSent(err error) OwnerOutcome {
	reason := errs.CodeOf(err)
	if reason == "" {
		reason = "tenancy.owner.not_invited"
	}
	return OwnerOutcome{Status: OwnerNotSent, Reason: reason, Unsupported: errs.KindOf(err) == errs.Unsupported}
}

// creator decides who may create a tenant (ADR-23 R59.8.2). System work may
// create one with OperatorID 0 (no operator membership); a User actor must
// name an operator (itself, actor.Account(), or another one checked by the
// repository); every other actor is refused, as authz already refuses it.
func creator(ctx context.Context, operatorID uint) error {
	actor := kernelscope.From(ctx).Actor
	if actor.Kind == kernelscope.System {
		return nil
	}
	if _, ok := actor.Account(); !ok || actor.Kind != kernelscope.User {
		return domain.ErrForbidden
	}
	if operatorID == 0 {
		return domain.ErrInvalid
	}
	return nil
}
func (a *Administration) mutate(ctx context.Context, id uint, fn func() error) error {
	return a.manage.writable(ctx, id, fn)
}
func (a *Administration) Update(ctx context.Context, id uint, in TenantInput) error {
	ctx, release, lockErr := a.locks.Acquire(ctx, "tenancy:tier-catalogue", true)
	if lockErr != nil {
		return lockErr
	}
	defer release()
	in, err := a.normalize(ctx, in)
	if err != nil {
		return err
	}
	err = a.mutate(ctx, id, func() error {
		tenant, err := a.manage.tenants.Get(ctx, id)
		if err != nil {
			return err
		}
		if err = tenant.CheckPlatformLicence(in.LicenseStatus, in.TierCode, in.LicenseStartsAt, in.LicenseEndsAt, time.Now()); err != nil {
			return err
		}
		return a.repo.UpdateTenant(ctx, id, in)
	})
	return a.done(ctx, "tenant.updated", "tenant", id, in.Name, err, after(map[string]any{"name": in.Name, "slug": in.Slug, "tier": in.TierCode, "license_status": in.LicenseStatus}), nil)
}
func (a *Administration) Archive(ctx context.Context, id uint) error {
	return a.done(ctx, "tenant.archived", "tenant", id, "", a.mutate(ctx, id, func() error {
		if err := a.manage.protect(ctx, id); err != nil {
			return err
		}
		return a.repo.ArchiveTenant(ctx, id, true)
	}), nil, nil)
}

// Restore unarchives a tenant. Its store is migrated first, under the
// tenant's exclusive lock, so the tenant is never entered on an old schema
// (ADR-23 R61.5); a failed migration leaves it archived.
func (a *Administration) Restore(ctx context.Context, id uint) error {
	return a.done(ctx, "tenant.restored", "tenant", id, "", a.manage.writableState(ctx, id, true, func() error {
		tenant, err := a.manage.tenants.Get(ctx, id)
		if err != nil {
			return err
		}
		if a.manage.storage == nil {
			return errors.New("tenant storage is unavailable")
		}
		if err := a.manage.storage.Prepare(ctx, tenant.Connection); err != nil {
			return err
		}
		return a.repo.ArchiveTenant(ctx, id, false)
	}), nil, nil)
}
func (a *Administration) Tiers(ctx context.Context) ([]domain.Tier, error) { return a.repo.Tiers(ctx) }
func (a *Administration) SaveTier(ctx context.Context, in TierInput) error {
	in.Code = strings.TrimSpace(in.Code)
	in.Name = coredomain.CleanName(in.Name)
	in.Description = strings.TrimSpace(in.Description)
	code, err := domain.NormalizeSlug(in.Code)
	if err != nil || code != in.Code || in.Name == "" || len(in.Name) > 200 || len(in.Description) > 10000 {
		return domain.ErrInvalid
	}
	ctx, release, err := a.locks.Acquire(ctx, "tenancy:tier-catalogue", true)
	if err != nil {
		return err
	}
	defer release()
	return a.done(ctx, "tier.saved", "tier", in.Code, in.Name, a.repo.SaveTier(ctx, in), after(map[string]any{"code": in.Code, "name": in.Name, "active": in.Active}), nil)
}
func (a *Administration) DeleteTier(ctx context.Context, code string) error {
	if _, err := domain.NormalizeSlug(code); err != nil {
		return err
	}
	ctx, release, err := a.locks.Acquire(ctx, "tenancy:tier-catalogue", true)
	if err != nil {
		return err
	}
	defer release()
	return a.done(ctx, "tier.deleted", "tier", code, code, a.repo.DeleteTier(ctx, code), nil, nil)
}
func (a *Administration) RemoveDomain(ctx context.Context, id uint, host string) error {
	host, err := domain.NormalizeHost(host)
	if err != nil {
		return err
	}
	return a.done(ctx, "domain.removed", "tenant", id, host, a.mutate(ctx, id, func() error {
		details, err := a.repo.TenantDetails(ctx, id)
		if err != nil {
			return err
		}
		if err = domain.CheckRemoveDomain(details.Domains, host); err != nil {
			return err
		}
		return a.repo.RemoveDomain(ctx, id, host)
	}), after(map[string]any{"host": host}), nil)
}

// CreateTier and UpdateTier keep their permission-distinct HTTP operations
// atomic with respect to each other and tenant tier assignments.
func (a *Administration) CreateTier(ctx context.Context, in TierInput) error {
	return a.writeTier(ctx, in, false)
}
func (a *Administration) UpdateTier(ctx context.Context, in TierInput) error {
	return a.writeTier(ctx, in, true)
}
func (a *Administration) writeTier(ctx context.Context, in TierInput, exists bool) error {
	in.Code = strings.TrimSpace(in.Code)
	in.Name = coredomain.CleanName(in.Name)
	in.Description = strings.TrimSpace(in.Description)
	code, err := domain.NormalizeSlug(in.Code)
	if ((exists || in.Code != "") && (err != nil || code != in.Code)) || in.Name == "" || len(in.Name) > 200 || len(in.Description) > 10000 {
		return domain.ErrInvalid
	}
	ctx, release, err := a.locks.Acquire(ctx, "tenancy:tier-catalogue", true)
	if err != nil {
		return err
	}
	defer release()
	tiers, err := a.repo.Tiers(ctx)
	if err != nil {
		return err
	}
	if in.Code == "" {
		codes := make([]string, 0, len(tiers))
		for _, tier := range tiers {
			codes = append(codes, tier.Code)
		}
		// A deleted code may still own Licensing grants. Fresh identities keep
		// automatic name-based creation from reviving those grants.
		identity, err := uuid.NewRandom()
		if err != nil {
			return err
		}
		prefix := domain.TierCodeFromName(in.Name, codes)
		if len(prefix) > 30 {
			prefix = strings.TrimRight(prefix[:30], "-")
		}
		in.Code = prefix + "-" + strings.ReplaceAll(identity.String(), "-", "")
	}
	found := false
	for _, tier := range tiers {
		if tier.Code == in.Code {
			found = true
			break
		}
	}
	if found != exists {
		if found {
			return domain.ErrConflict
		}
		return domain.ErrNotFound
	}
	return a.done(ctx, "tier.saved", "tier", in.Code, in.Name, a.repo.SaveTier(ctx, in), after(map[string]any{"code": in.Code, "name": in.Name, "active": in.Active}), nil)
}
