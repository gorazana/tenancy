package repositories

import (
	"context"
	"testing"

	"github.com/goravel/framework/contracts/database/orm"
	contractsfoundation "github.com/goravel/framework/contracts/foundation"
	"github.com/goravel/framework/foundation"
	kernelscope "github.com/gorazana/core/kernel/scope"
	tenancycontracts "github.com/gorazana/tenancy/contracts"
)

func TestHelpBrandingRejectsAbsentTrustedScope(t *testing.T) {
	for _, ctx := range []context.Context{context.Background(), tenancycontracts.WithStore(context.Background(), "shared")} {
		if done, err := HelpBranding(ctx); done || err == nil {
			t.Fatal("branding read without resolved tenant")
		}
	}
}

type helpBrandingApp struct {
	contractsfoundation.Application
	database orm.Orm
}

func (a helpBrandingApp) MakeOrm() orm.Orm { return a.database }

type helpBrandingORM struct {
	orm.Orm
	query func(context.Context) orm.Query
	ctx   context.Context
}

func (o helpBrandingORM) WithContext(ctx context.Context) orm.Orm { o.ctx = ctx; return o }
func (o helpBrandingORM) Query() orm.Query                        { return o.query(o.ctx) }

func TestHelpBrandingUsesKernelTenantWithoutPhysicalStore(t *testing.T) {
	repo := repositoryFixture(t)
	tenant, err := repo.Create(t.Context(), "Original", "original", "shared", 41)
	if err != nil {
		t.Fatal(err)
	}
	other, err := repo.Create(t.Context(), "Other", "other", "shared", 42)
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.SetLogo(t.Context(), other.ID, "other-logo.png"); err != nil {
		t.Fatal(err)
	}
	previous := foundation.App
	foundation.App = helpBrandingApp{Application: previous, database: helpBrandingORM{query: repo.query}}
	t.Cleanup(func() { foundation.App = previous })
	ctx := kernelscope.WithTenant(t.Context(), kernelscope.TenantID(tenant.ID))
	if done, err := HelpBranding(ctx); done || err != nil {
		t.Fatalf("another tenant's branding leaked or a physical store was required: %v, %v", done, err)
	}
	if err := repo.SetLogo(t.Context(), tenant.ID, "own-logo.png"); err != nil {
		t.Fatal(err)
	}
	if done, err := HelpBranding(ctx); !done || err != nil {
		t.Fatalf("kernel scope did not select its own branding: %v, %v", done, err)
	}
}
