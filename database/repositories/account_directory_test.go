package repositories

import (
	"context"
	"errors"
	"github.com/gorazana/core/kernel/errs"
	kernelscope "github.com/gorazana/core/kernel/scope"
	"reflect"
	"testing"

	"github.com/gorazana/core/contracts/security"
	"github.com/gorazana/tenancy/domain"
)

func TestMembershipsRequireExplicitActiveProviderAccount(t *testing.T) {
	repo := repositoryFixture(t)
	ctx := t.Context()
	tenant, err := repo.Create(ctx, "Independent", "independent", "shared", 41)
	if err != nil {
		t.Fatal(err)
	}
	for _, status := range []string{"", "inactive", "suspended", "deleted", "ACTIVE", "unknown"} {
		repo.directory.status(41, status)
		if member, err := repo.IsMember(ctx, tenant.ID, 41); err != nil || member {
			t.Errorf("status %q granted membership: %v, %v", status, member, err)
		}
		if tenants, err := repo.ListForUser(ctx, 41); err != nil || len(tenants) != 0 {
			t.Errorf("status %q listed memberships: %v, %v", status, tenants, err)
		}
	}
	// Provider adapters own normalization of legacy nullable status columns.
	repo.directory.status(41, "active")
	if member, err := repo.IsMember(ctx, tenant.ID, 41); err != nil || !member {
		t.Fatalf("normalized active account denied: %v, %v", member, err)
	}
	if count, err := repo.pool.Count("SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = 'users'"); err != nil || count != 0 {
		t.Fatalf("repository unexpectedly needs an authentication table: %d, %v", count, err)
	}
}

func TestProviderFailureAndMalformedAccountsNeverGrantMembership(t *testing.T) {
	repo := repositoryFixture(t)
	ctx := t.Context()
	tenant, err := repo.Create(ctx, "Independent", "independent", "shared", 41)
	if err != nil {
		t.Fatal(err)
	}
	outage := errors.New("directory unavailable")
	repo.directory.err = outage // Even with a partial active account result.
	if member, err := repo.IsMember(ctx, tenant.ID, 41); member || !errors.Is(err, outage) {
		t.Fatalf("directory outage granted access: %v, %v", member, err)
	}
	if tenants, err := repo.ListForUser(ctx, 41); len(tenants) != 0 || !errors.Is(err, outage) {
		t.Fatalf("directory outage listed memberships: %v, %v", tenants, err)
	}
	if err := repo.AddMember(ctx, tenant.ID, 42); !errors.Is(err, outage) {
		t.Fatalf("directory outage accepted a member: %v", err)
	}
	if _, err := repo.Create(ctx, "Refused", "refused", "shared", 41); !errors.Is(err, outage) {
		t.Fatalf("directory outage created tenant: %v", err)
	}
	if _, err := repo.TenantDetails(ctx, tenant.ID); !errors.Is(err, outage) {
		t.Fatalf("directory outage silently hid operators: %v", err)
	}
	if count, err := repo.pool.Count("SELECT COUNT(*) FROM tenants"); err != nil || count != 1 {
		t.Fatalf("directory outage changed metadata: %d, %v", count, err)
	}
	repo.directory.err = nil
	repo.directory.rows[41] = security.Account{ID: 42, Active: true}
	if member, err := repo.IsMember(ctx, tenant.ID, 41); err != nil || member {
		t.Fatalf("mismatched provider identity granted membership: %v, %v", member, err)
	}
	repo.accounts = func() security.Accounts { return nil }
	if member, err := repo.IsMember(ctx, tenant.ID, 41); member || err == nil {
		t.Fatalf("missing directory capability granted membership: %v, %v", member, err)
	}
}

func TestDeletedAccountCannotCreateOrReAddDanglingMembership(t *testing.T) {
	repo := repositoryFixture(t)
	ctx := t.Context()
	tenant, err := repo.Create(ctx, "Independent", "independent", "shared", 41)
	if err != nil {
		t.Fatal(err)
	}
	delete(repo.directory.rows, 41)
	if err := repo.AddMember(ctx, tenant.ID, 41); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("deleted account re-added through dangling row: %v", err)
	}
	if _, err := repo.Create(ctx, "Missing owner", "missing-owner", "shared", 41); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("deleted account created a tenant: %v", err)
	}
	if err := repo.AddMember(ctx, 999999, 42); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("missing tenant accepted a member: %v", err)
	}
}

func TestTenantDetailsBatchesProviderAccountsAndPreservesOrder(t *testing.T) {
	repo := repositoryFixture(t)
	ctx := t.Context()
	tenant, err := repo.Create(ctx, "Independent", "independent", "shared", 42)
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.AddMember(ctx, tenant.ID, 41); err != nil {
		t.Fatal(err)
	}
	repo.directory.rows[43] = security.Account{ID: 43, Name: "Deleted operator", Active: true}
	if err := repo.AddMember(ctx, tenant.ID, 43); err != nil {
		t.Fatal(err)
	}
	delete(repo.directory.rows, 43)
	repo.directory.status(42, "inactive")
	repo.directory.calls = nil
	details, err := repo.TenantDetails(ctx, tenant.ID)
	if err != nil {
		t.Fatal(err)
	}
	want := []domain.Operator{{UserID: 41, Name: "First operator", Email: "first@example.test"}, {UserID: 42, Name: "Second operator", Email: "second@example.test"}}
	if !reflect.DeepEqual(details.Operators, want) {
		t.Fatalf("operator projections = %+v, want %+v", details.Operators, want)
	}
	if !reflect.DeepEqual(repo.directory.calls, [][]uint{{41, 42, 43}}) {
		t.Fatalf("operator lookup was not a single ordered batch: %v", repo.directory.calls)
	}
}

func TestAccountLookupPropagatesCancellation(t *testing.T) {
	repo := repositoryFixture(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if member, err := repo.IsMember(ctx, 1, 41); member || !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled account read = %v, %v", member, err)
	}
}

func TestRestoreOwnershipRechecksProviderAccount(t *testing.T) {
	repo := repositoryFixture(t)
	ctx := t.Context()
	created, err := repo.RestoreTenant(ctx, "synthetic-operation", 41, true)
	if err != nil || created == nil {
		t.Fatalf("active restore owner: %+v, %v", created, err)
	}
	repo.directory.status(41, "inactive")
	if _, err := repo.RestoreTenant(ctx, "synthetic-operation", 41, false); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("inactive account reused restore ownership: %v", err)
	}
	delete(repo.directory.rows, 41)
	if _, err := repo.RestoreTenant(ctx, "another-operation", 41, true); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("deleted account created restore ownership: %v", err)
	}
}

// ADR-23 R59.8.1/R59.8.2: without security.accounts only the User actor in
// scope is known; naming another operator is Unsupported and writes nothing;
// System creates a tenant with no operator.
func TestUnboundAccountsKnowOnlyTheActorInScope(t *testing.T) {
	repo := repositoryFixture(t)
	repo.accounts = func() security.Accounts { return nil }
	user := kernelscope.WithActor(t.Context(), kernelscope.Actor{Kind: kernelscope.User, ID: 5})
	tenant, err := repo.Create(user, "Own", "own", "shared", 5)
	if err != nil {
		t.Fatal(err)
	}
	if member, err := repo.IsMember(user, tenant.ID, 5); err != nil || !member {
		t.Fatalf("creator membership: %v, %v", member, err)
	}
	if _, err := repo.Create(user, "Other", "other", "shared", 6); errs.CodeOf(err) != "tenancy.accounts.unbound" {
		t.Fatalf("another operator without accounts: %v", err)
	}
	if err := repo.AddMember(user, tenant.ID, 6); errs.CodeOf(err) != "tenancy.accounts.unbound" {
		t.Fatalf("member add without accounts: %v", err)
	}
	if _, err := repo.Create(user, "Nobody", "nobody", "shared", 0); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("user without operator: %v", err)
	}
	system := kernelscope.WithActor(t.Context(), kernelscope.Actor{Kind: kernelscope.System})
	seeded, err := repo.Create(system, "Seeded", "seeded", "shared", 0)
	if err != nil {
		t.Fatal(err)
	}
	if count, err := repo.pool.Count("SELECT COUNT(*) FROM tenants"); err != nil || count != 2 {
		t.Fatalf("tenants written: %d, %v", count, err)
	}
	if count, err := repo.pool.Count("SELECT COUNT(*) FROM tenant_landlord_access"); err != nil || count != 1 {
		t.Fatalf("memberships written: %d, %v", count, err)
	}
	details, err := repo.TenantDetails(user, tenant.ID)
	if err != nil || len(details.Operators) != 1 || details.Operators[0].UserID != 5 || details.Operators[0].Name != "" {
		t.Fatalf("operators by id: %+v, %v", details, err)
	}
	if details, err := repo.TenantDetails(system, seeded.ID); err != nil || len(details.Operators) != 0 {
		t.Fatalf("system tenant operators: %+v, %v", details, err)
	}
}
