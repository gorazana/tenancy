package console

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/gorazana/tenancy/config"
	"github.com/gorazana/tenancy/domain"

	"github.com/goravel/framework/contracts/console"
	"github.com/goravel/framework/contracts/console/command"
	"github.com/gorazana/core/contracts/security"
	"github.com/gorazana/core/facades"
	"github.com/gorazana/core/kernel/errs"
	kernelscope "github.com/gorazana/core/kernel/scope"
	"github.com/gorazana/tenancy/contracts"
	"github.com/gorazana/tenancy/usecases"
)

// Create is the operator command behind the installation wizard's "create
// the first tenant": Administration.Create, the one creation use case of the
// platform pages and the API (ADR-23 R62.3), on shared storage, with its
// web address and, when named, its owner invited. It is idempotent: a
// domain that already belongs to a tenant repairs that tenant's catalogue
// and changes nothing else.
type Create struct{}

func (*Create) Signature() string { return "tenant:create" }
func (*Create) Description() string {
	return "Create a tenant on shared storage with its web address, and invite its owner"
}
func (*Create) Extend() command.Extend {
	return command.Extend{Category: "tenant", Flags: []command.Flag{
		&command.StringFlag{Name: "name", Usage: "Tenant name"},
		&command.StringFlag{Name: "slug", Usage: "Tenant slug"},
		&command.StringFlag{Name: "domain", Usage: "Web address (primary domain), e.g. acme.localhost"},
		&command.StringFlag{Name: "owner-name", Usage: "Optional name of the tenant owner to invite (with --owner-email)"},
		&command.StringFlag{Name: "owner-email", Usage: "Optional e-mail of the tenant owner to invite (with --owner-name; needs security.accounts to send it)"},
		&command.StringFlag{Name: "operator-email", Usage: "Optional e-mail of the active installation account given membership (needs security.accounts)"},
	}}
}

// createOptions are the command's flags.
type createOptions struct {
	name, slug, host, ownerName, ownerEmail, operator string
}

func (*Create) Handle(ctx console.Context) error {
	in := createOptions{name: ctx.Option("name"), slug: ctx.Option("slug"), host: ctx.Option("domain"),
		ownerName: strings.TrimSpace(ctx.Option("owner-name")), ownerEmail: strings.TrimSpace(ctx.Option("owner-email")), operator: strings.TrimSpace(ctx.Option("operator-email"))}
	if in.name == "" || in.slug == "" || in.host == "" {
		return errors.New("--name, --slug and --domain are required")
	}
	// Commands create as System (ADR-23 R59.7.4, R59.8.2): without
	// --operator-email the tenant has no operator; with it, security.accounts
	// must be bound (R59.8.1). An owner named while accounts are unbound is
	// reported as not invited (R62.3).
	if in.operator != "" && !accountsBound() {
		return unboundAccounts()
	}
	host, err := domain.NormalizeHost(in.host)
	if err != nil {
		return errors.New("--domain must be a host name such as acme.localhost")
	}
	in.host = host
	repo, err := facades.Resolve[contracts.Repository](contracts.RepositoryBinding)
	if err != nil {
		return err
	}
	permissions, err := facades.Resolve[*usecases.Permissions]("tenancy.permissions")
	if err != nil {
		return err
	}
	admin, err := facades.Resolve[*usecases.Administration]("tenancy.administration")
	if err != nil {
		return err
	}
	if config.OrganisationMode() == "single" {
		if in.ownerName == "" && in.ownerEmail != "" {
			in.ownerName = facades.Config().GetString("tenancy.install_owner_name")
		}
		if err := ownerFlags(in); err != nil {
			return err
		}
		return createSingle(ctx, repo, permissions, admin, in)
	}
	if config.OrganisationMode() != "multi" {
		return errors.New("invalid organisation mode")
	}
	if err := ownerFlags(in); err != nil {
		return err
	}
	if existing, err := repo.FindByHost(ctx, host); err == nil && existing != nil {
		// A rerun repairs an interrupted first run: syncing the tenant's
		// permission catalogue again is idempotent.
		if err := permissions.Execute(ctx, existing.ID); err != nil {
			return err
		}
		if in.ownerEmail != "" {
			if err := inviteMissing(ctx, admin, existing.ID, in); err != nil {
				return err
			}
		}
		ctx.Info("Tenant " + strconv.FormatUint(uint64(existing.ID), 10) + " (" + existing.Name + ") already uses " + host + "; nothing else changed.")
		return nil
	}
	operatorID, err := operatorByEmail(ctx, in.operator)
	if err != nil {
		return err
	}
	// Create saves the tenant with its web address, installs every
	// registered tenant permission catalogue and invites the owner.
	tenant, outcome, err := admin.Create(ctx, usecases.TenantInput{Name: in.name, Slug: in.slug, Host: host, OperatorID: operatorID, OwnerName: in.ownerName, OwnerEmail: in.ownerEmail})
	if tenant == nil {
		return createError(err)
	}
	if err != nil && !errors.Is(err, usecases.ErrPermissionsNotInstalled) {
		return err
	}
	if err != nil {
		ctx.Warning("Tenant " + strconv.FormatUint(uint64(tenant.ID), 10) + ": " + err.Error())
	}
	ctx.Success("Created tenant " + strconv.FormatUint(uint64(tenant.ID), 10) + " (" + tenant.Name + ") on " + host + ".")
	reportOwner(ctx, outcome, in.ownerEmail)
	return nil
}

// ownerFlags checks that the owner is named by both flags or neither.
func ownerFlags(in createOptions) error {
	if (in.ownerName == "") != (in.ownerEmail == "") {
		return errors.New("--owner-name and --owner-email name the tenant owner to invite: give both or neither")
	}
	return nil
}

// createError explains a creation that saved nothing.
func createError(err error) error {
	switch {
	case errs.Is(err, "tenancy.host.taken"):
		return errors.New("--domain is already used by another tenant")
	case errors.Is(err, domain.ErrInvalid):
		if typed := errs.From(err); typed != nil && len(typed.Fields) > 0 {
			return errors.New("invalid --" + map[string]string{"host": "domain", "owner_name": "owner-name", "owner_email": "owner-email"}[typed.Fields[0].Path] + " (or --name, --slug)")
		}
	}
	if err == nil {
		return errors.New("the tenant was not created")
	}
	return err
}

// reportOwner prints the owner invitation of a creation (ADR-23 R62.3):
// the link is printed once, on its own line, only when it was not emailed.
func reportOwner(ctx console.Context, outcome usecases.OwnerOutcome, email string) {
	switch outcome.Status {
	case usecases.OwnerMailed:
		ctx.Info("Invitation emailed to " + email + ".")
	case usecases.OwnerLink:
		ctx.Warning("No invitation email was sent. Copy this link and give it to the owner (it works once and is not shown again):")
		ctx.Line(outcome.Link.URL)
	case usecases.OwnerNotSent:
		if outcome.Unsupported {
			ctx.Warning("No invitation was sent: the identity provider cannot invite (" + outcome.Reason + "). Invite the owner from the People tab.")
			return
		}
		ctx.Warning("No invitation was sent (" + outcome.Reason + "). Invite the owner from the People tab.")
	}
}

// inviteMissing invites the owner of an existing tenant on a rerun, only
// when the tenant has no account with this email (ADR-23 R62.3).
func inviteMissing(ctx console.Context, admin *usecases.Administration, id uint, in createOptions) error {
	link, exists, err := admin.Owners().InviteIfAbsent(ctx, id, in.ownerName, in.ownerEmail)
	switch {
	case exists:
		ctx.Info("The owner " + in.ownerEmail + " already has an account; nothing changed.")
		return nil
	case link.URL != "":
		status := usecases.OwnerLink
		if link.Mailed {
			status = usecases.OwnerMailed
		}
		reportOwner(ctx, usecases.OwnerOutcome{Status: status, Link: &link}, in.ownerEmail)
		if err != nil {
			ctx.Warning(err.Error())
		}
		return nil
	case err != nil:
		reason := errs.CodeOf(err)
		if reason == "" {
			return err
		}
		reportOwner(ctx, usecases.OwnerOutcome{Status: usecases.OwnerNotSent, Reason: reason, Unsupported: errs.KindOf(err) == errs.Unsupported}, in.ownerEmail)
	}
	return nil
}

// createSingle is the installer-only path, serialized across processes using
// the existing deployment lock. It resumes a tenant whose permissions or
// owner were not installed, but never adopts an unrelated tenant.
func createSingle(ctx console.Context, repo contracts.Repository, permissions *usecases.Permissions, admin *usecases.Administration, in createOptions) error {
	cfg := facades.Config()
	if in.name != cfg.GetString("tenancy.default_name") || in.host != cfg.GetString("tenancy.default_host") {
		return errors.New("requested organisation differs from installation configuration")
	}
	if want := cfg.GetString("tenancy.default_owner_email"); want != "" && in.ownerEmail != "" && !strings.EqualFold(in.ownerEmail, want) {
		return errors.New("--owner-email differs from the installation configuration")
	}
	hosts, _ := cfg.Get("tenancy.landlord_domains").([]string)
	for _, h := range hosts {
		if normalized, err := domain.NormalizeHost(h); err == nil && normalized == in.host {
			return errors.New("organisation host must differ from recovery host")
		}
	}
	normalized, err := domain.NormalizeSlug(in.slug)
	if err != nil {
		return err
	}
	locks, err := facades.Resolve[contracts.Locks](contracts.LocksBinding)
	if err != nil {
		return err
	}
	owned, release, err := locks.Acquire(ctx, "tenancy:single-provision", true)
	if err != nil {
		return err
	}
	defer release()
	operatorID, err := operatorByEmail(owned, in.operator)
	if err != nil {
		return err
	}
	tenants, err := repo.List(owned)
	if err != nil {
		return err
	}
	id := config.DefaultOrganisation()
	if len(tenants) > 1 || (id != 0 && (len(tenants) != 1 || tenants[0].ID != id)) {
		return errors.New("single-organisation installation has inconsistent tenant records")
	}
	if len(tenants) == 0 {
		tenant, outcome, err := admin.Create(usecases.WithSingleProvision(owned), usecases.TenantInput{Name: in.name, Slug: normalized, Host: in.host, OperatorID: operatorID, OwnerName: in.ownerName, OwnerEmail: in.ownerEmail})
		if tenant == nil {
			return createError(err)
		}
		if err != nil && !errors.Is(err, usecases.ErrPermissionsNotInstalled) {
			return err
		}
		if err != nil {
			ctx.Warning(err.Error())
		}
		reportOwner(ctx, outcome, in.ownerEmail)
		if in.ownerEmail == "" {
			ctx.Warning("No owner invitation was sent: no --owner-email was given. Invite the owner from the organisation's People tab.")
		}
		if err = config.PersistDefault(tenant.ID); err != nil {
			return err
		}
		ctx.Success("Default organisation provisioned on " + in.host + ".")
		return nil
	}
	tenant := &tenants[0]
	member := operatorID == 0
	if operatorID != 0 {
		if member, err = repo.IsMember(owned, tenant.ID, operatorID); err != nil {
			return err
		}
	}
	if tenant.Slug != normalized || tenant.Name != in.name || tenant.PlatformSite() || !member {
		return errors.New("existing organisation does not match installation")
	}
	domains, err := repo.Domains(owned, tenant.ID)
	if err != nil {
		return err
	}
	if domain.PrimaryHost(domains[tenant.ID]) != in.host {
		return errors.New("default organisation domain is inconsistent")
	}
	if err = permissions.Execute(owned, tenant.ID); err != nil {
		return err
	}
	if in.ownerEmail != "" {
		if err := inviteMissing(ctx, admin, tenant.ID, in); err != nil {
			return err
		}
	}
	if err = config.PersistDefault(tenant.ID); err != nil {
		return err
	}
	ctx.Success("Default organisation provisioned on " + in.host + ".")
	return nil
}

// operatorByEmail finds the active installation account with this email
// through security.accounts in installation scope (ADR-23 R43).
// An empty email is no operator (System creation, ADR-23 R59.8.2).
func operatorByEmail(ctx context.Context, email string) (uint, error) {
	if email == "" {
		return 0, nil
	}
	accounts, err := facades.Resolve[security.Accounts](security.AccountsBinding)
	if err != nil {
		return 0, err
	}
	account, found, err := accounts.ByEmail(kernelscope.WithTenant(ctx, 0), email)
	if err != nil {
		return 0, err
	}
	if !found || !account.Active || account.ID == 0 {
		return 0, errors.New("no active platform account uses --operator-email")
	}
	return uint(account.ID), nil
}

// accountsBound reports whether security.accounts is bound, resolved now
// (ADR-23 R59.8.1).
func accountsBound() bool {
	_, err := facades.Resolve[security.Accounts](security.AccountsBinding)
	return err == nil
}

func unboundAccounts() error {
	return errs.New(errs.Unsupported, "tenancy.accounts.unbound", "--operator-email needs an identity provider (security.accounts is not bound); omit it to create the tenant without an operator")
}
