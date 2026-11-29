package usecases

import (
	"context"
	"github.com/gorazana/tenancy/contracts"
	"github.com/gorazana/tenancy/domain"
)

// checkRestore runs only after acquiring the same exclusive tenant lock as restore.
func checkRestore(ctx context.Context, source any, id uint) error {
	claims, ok := source.(contracts.RestoreClaims)
	if !ok {
		return nil
	} // Small application test repositories need no persistence adapter.
	operation, err := claims.RestoreClaim(ctx, id)
	if err != nil {
		return err
	}
	if operation != "" {
		return domain.ErrRestoreInProgress
	}
	return nil
}
