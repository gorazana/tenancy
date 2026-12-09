package usecases

import (
	"context"
	"errors"
	tenancycontracts "github.com/gorazana/tenancy/contracts"
	"github.com/gorazana/tenancy/domain"
	"testing"
)

type restoreLocks struct{ held int }

func (l *restoreLocks) Acquire(ctx context.Context, _ string, _ bool) (context.Context, func(), error) {
	l.held++
	return ctx, func() { l.held-- }, nil
}
func TestRestoreExistingRequiresSuspensionAndExplicitConfirmation(t *testing.T) {
	for _, test := range []struct {
		status  string
		confirm bool
	}{{domain.StatusActive, true}, {domain.StatusSuspended, false}, {domain.StatusMoving, true}} {
		repo := &tenantRepository{tenant: domain.Tenant{ID: 7, Connection: "shared", Status: test.status}}
		locks := &restoreLocks{}
		service := Restores{Tenants: repo, Locks: locks}
		err := service.WithTarget(context.Background(), tenancycontracts.TenantRestoreRequest{OperationID: "synthetic-restore", ActorID: 1, TenantID: 7, ConfirmReplace: test.confirm}, func(context.Context, tenancycontracts.TenantRestoreSession) error {
			t.Fatal("unsafe restore callback ran")
			return nil
		})
		if err == nil || locks.held != 0 {
			t.Fatalf("unsafe target accepted or lock leaked: %s %v %v", test.status, test.confirm, err)
		}
	}
}

func TestSingleDeploymentRefusesNewOrOtherRestoreTargets(t *testing.T) {
	service := Restores{SingleDeployment: true, DefaultOrganisation: 7}
	for _, id := range []uint{0, 8} {
		err := service.WithTarget(context.Background(), tenancycontracts.TenantRestoreRequest{OperationID: "single-test", ActorID: 1, TenantID: id, ConfirmReplace: true}, func(context.Context, tenancycontracts.TenantRestoreSession) error {
			t.Fatal("unexpected restore")
			return nil
		})
		if !errors.Is(err, domain.ErrForbidden) {
			t.Fatalf("target %d: %v", id, err)
		}
	}
}
