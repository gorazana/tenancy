package console

import (
	"context"
	"errors"
	"github.com/gorazana/tenancy/config"
	"github.com/gorazana/tenancy/domain"
	"strconv"
	"strings"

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
// the first tenant": the same Administration.Create and Manage.AddDomain use
// cases as the platform pages, on shared storage, owned by an existing
// landlord account. It is idempotent: a domain that already belongs to a
// tenant reports that tenant and changes nothing.
type Create struct{}

func (*Create) Signature() string { return "tenant:create" }
func (*Create) Description() string {
	return "Create a tenant on shared storage with its first domain, owned by a landlord account"
}
func (*Create) Extend() command.Extend {
	return command.Extend{Category: "tenant", Flags: []command.Flag{
		&command.StringFlag{Name: "name", Usage: "Tenant name"},
		&command.StringFlag{Name: "slug", Usage: "Tenant slug"},
		&command.StringFlag{Name: "domain", Usage: "First (primary) domain, e.g. acme.localhost"},
		&command.StringFlag{Name: "owner-email", Usage: "Optional e-mail of the landlord account that owns the tenant (needs security.accounts)"},
	}}
}

func (*Create) Handle(ctx console.Context) error {
	name, slug, host, owner := ctx.Option("name"), ctx.Option("slug"), ctx.Option("domain"), ctx.Option("owner-email")
	if name == "" || slug == "" || host == "" {
		return errors.New("--name, --slug and --domain are required")
	}
	// Commands create as System (ADR-23 R59.7.4, R59.8.2): without
	// --owner-email the tenant has no operator; with it, security.accounts
	// must be bound (R59.8.1).
	if owner != "" && !accountsBound() {
		return unboundAccounts()
	}
	host, err := domain.NormalizeHost(host)
	if err != nil {
		return errors.New("--domain must be a host name such as acme.localhost")
	}
	repo, err := facades.Resolve[contracts.Repository](contracts.RepositoryBinding)
	if err != nil {
		return err
	}
	permissions, err := facades.Resolve[*usecases.Permissions]("tenancy.permissions")
	if err != nil {
		return err
	}
	if config.OrganisationMode() == "single" {
		return createSingle(ctx, repo, permissions, name, slug, host, owner)
	}
	if config.OrganisationMode() != "multi" {
		return errors.New("invalid organisation mode")
	}
	if existing, err := repo.FindByHost(ctx, host); err == nil && existing != nil {
		// A rerun repairs an interrupted first run: syncing the tenant's
		// permission catalogue again is idempotent.
		if err := permissions.Execute(ctx, existing.ID); err != nil {
			return err
		}
		ctx.Info("Tenant " + strconv.FormatUint(uint64(existing.ID), 10) + " (" + existing.Name + ") already uses " + host + "; nothing changed.")
		return nil
	}
	ownerID, err := operatorByEmail(ctx, owner)
	if err != nil {
		return err
	}
	admin, err := facades.Resolve[*usecases.Administration]("tenancy.administration")
	if err != nil {
		return err
	}
	manage, err := facades.Resolve[*usecases.Manage]("tenancy.manage")
	if err != nil {
		return err
	}
	// Create installs every registered tenant permission catalogue.
	tenant, err := admin.Create(domain.WithCommand(ctx), usecases.TenantInput{Name: name, Slug: slug, OwnerID: ownerID})
	if errors.Is(err, usecases.ErrPermissionsNotInstalled) && tenant != nil {
		ctx.Warning("Tenant " + strconv.FormatUint(uint64(tenant.ID), 10) + ": " + err.Error())
	} else if err != nil {
		return err
	}
	if err := manage.AddDomain(ctx, tenant.ID, host); err != nil {
		return errors.New("tenant " + strconv.FormatUint(uint64(tenant.ID), 10) + " was created but its domain was not added: " + err.Error())
	}
	ctx.Success("Created tenant " + strconv.FormatUint(uint64(tenant.ID), 10) + " (" + tenant.Name + ") on " + host + ".")
	return nil
}

// createSingle is the installer-only path, serialized across processes using
// the existing deployment lock. It resumes a tenant created before its domain,
// permissions or owner were installed, but never adopts an unrelated tenant.
func createSingle(ctx console.Context, repo contracts.Repository, permissions *usecases.Permissions, name, slug, host, owner string) error {
	cfg := facades.Config()
	if name != cfg.GetString("tenancy.default_name") || host != cfg.GetString("tenancy.default_host") || (owner != "" && !strings.EqualFold(owner, cfg.GetString("tenancy.default_owner_email"))) {
		return errors.New("requested organisation differs from installation configuration")
	}
	hosts, _ := cfg.Get("tenancy.landlord_domains").([]string)
	for _, h := range hosts {
		if normalized, err := domain.NormalizeHost(h); err == nil && normalized == host {
			return errors.New("organisation host must differ from recovery host")
		}
	}
	normalized, err := domain.NormalizeSlug(slug)
	if err != nil {
		return err
	}
	locks, err := facades.Resolve[contracts.Locks](contracts.LocksBinding)
	if err != nil {
		return err
	}
	owned, release, err := locks.Acquire(domain.WithCommand(ctx), "tenancy:single-provision", true)
	if err != nil {
		return err
	}
	defer release()
	ownerID, err := operatorByEmail(owned, owner)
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
	var tenant *domain.Tenant
	manage, err := facades.Resolve[*usecases.Manage]("tenancy.manage")
	if err != nil {
		return err
	}
	if len(tenants) == 1 {
		tenant = &tenants[0]
		member := ownerID == 0
		if ownerID != 0 {
			if member, err = repo.IsMember(owned, tenant.ID, ownerID); err != nil {
				return err
			}
		}
		if tenant.Slug != normalized || tenant.Name != name || tenant.PlatformSite() || !member {
			return errors.New("existing organisation does not match installation")
		}
	} else {
		admin, err := facades.Resolve[*usecases.Administration]("tenancy.administration")
		if err != nil {
			return err
		}
		tenant, err = admin.Create(usecases.WithSingleProvision(owned), usecases.TenantInput{Name: name, Slug: normalized, OwnerID: ownerID})
		if err != nil && !(tenant != nil && errors.Is(err, usecases.ErrPermissionsNotInstalled)) {
			return err
		}
	}
	domains, err := repo.Domains(owned, tenant.ID)
	if err != nil {
		return err
	}
	if len(domains[tenant.ID]) == 0 {
		if err = manage.AddDomain(owned, tenant.ID, host); err != nil {
			return err
		}
	} else if domain.PrimaryHost(domains[tenant.ID]) != host {
		return errors.New("default organisation domain is inconsistent")
	}
	if err = permissions.Execute(owned, tenant.ID); err != nil {
		return err
	}
	if owner == "" {
		ctx.Warning("No owner invitation was sent: no --owner-email was given. Invite the owner from the organisation's People tab.")
	} else if err = inviteSingleOwner(ctx, owned, repo, locks, permissions, tenant.ID, cfg.GetString("tenancy.install_owner_name"), owner); err != nil {
		return err
	}
	if err = config.PersistDefault(tenant.ID); err != nil {
		return err
	}
	ctx.Success("Default organisation provisioned on " + host + ".")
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
		return 0, errors.New("no active platform account uses --owner-email")
	}
	return uint(account.ID), nil
}

// inviteSingleOwner invites the organisation's owner through
// security.accounts (ADR-23 R43); no password is set here, the provider
// sends its own invitation. A rerun finds the account already in the
// tenant (errs.Conflict) and changes nothing. A provider that cannot invite
// leaves the organisation without an owner, reported as a warning.
func inviteSingleOwner(ctx console.Context, owned context.Context, repo contracts.Repository, locks contracts.Locks, permissions *usecases.Permissions, id uint, name, email string) error {
	storage, err := facades.Resolve[contracts.Storage](contracts.StorageBinding)
	if err != nil {
		return err
	}
	accounts, err := facades.Resolve[security.Accounts](security.AccountsBinding)
	if err != nil {
		accounts = nil
	}
	invitation := usecases.NewOwnerInvitation(repo, storage, locks, accounts)
	invitation.SetPermissions(permissions)
	_, err = invitation.Invite(owned, id, name, email)
	switch errs.KindOf(err) {
	case errs.Conflict:
		return nil
	case errs.Unsupported:
		ctx.Warning("No owner invitation was sent: the identity provider cannot send invitations. Invite the owner from the organisation's People tab.")
		return nil
	}
	return err
}

// accountsBound reports whether security.accounts is bound, resolved now
// (ADR-23 R59.8.1).
func accountsBound() bool {
	_, err := facades.Resolve[security.Accounts](security.AccountsBinding)
	return err == nil
}

func unboundAccounts() error {
	return errs.New(errs.Unsupported, "tenancy.accounts.unbound", "--owner-email needs an identity provider (security.accounts is not bound); omit it to create the tenant without an operator")
}
