package repositories

import (
	"context"
	c "github.com/gorazana/core/contracts"
	"testing"
)

func TestHelpBrandingRejectsAbsentTrustedScope(t *testing.T) {
	for _, ctx := range []context.Context{context.Background(), c.WithTenantScope(context.Background(), c.TenantScope{TenantID: 3})} {
		if done, err := HelpBranding(ctx); done || err == nil {
			t.Fatal("branding read without resolved tenant")
		}
	}
}
