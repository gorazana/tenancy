package controllers

import (
	"context"
	"testing"

	"github.com/goravel/framework/foundation"
	mocksfoundation "github.com/goravel/framework/mocks/foundation"
	corecontracts "github.com/gorazana/core/contracts"
)

type titleLabelKey struct{}

type titleTranslator struct{ corecontracts.Translator }

func (titleTranslator) Text(ctx context.Context, key string, _ map[string]any) string {
	if key == "tenancy.app_name" {
		return ctx.Value(titleLabelKey{}).(string)
	}
	return key
}

func TestTenantPageTitleUsesRequestWorkspaceLabelAndPreservesRecordName(t *testing.T) {
	original := foundation.App
	app := mocksfoundation.NewApplication(t)
	foundation.App = app
	t.Cleanup(func() { foundation.App = original })
	app.EXPECT().Make(corecontracts.TranslatorBinding).Return(titleTranslator{}, nil)
	for _, tc := range []struct{ label, record, want string }{
		{"Schools", "North Academy", "North Academy · Schools"},
		{"Cliniques", "Clinique du Centre", "Clinique du Centre · Cliniques"},
		{"Companies", "Tenant Review Team", "Tenant Review Team · Companies"},
	} {
		ctx := context.WithValue(context.Background(), titleLabelKey{}, tc.label)
		if got := tenantPageTitle(ctx, tc.record); got != tc.want {
			t.Errorf("title for %q = %q, want %q", tc.label, got, tc.want)
		}
	}
}
