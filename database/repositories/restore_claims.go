package repositories

import (
	"context"
	"github.com/gorazana/tenancy/database/entities"
	"github.com/gorazana/tenancy/domain"
	"time"
)

func (r *Tenants) RestoreClaim(ctx context.Context, id uint) (string, error) {
	var rows []entities.RestoreClaim
	if err := r.query(ctx).Model(&entities.RestoreClaim{}).Where("tenant_id = ?", id).Find(&rows); err != nil {
		return "", err
	}
	if len(rows) == 0 {
		return "", nil
	}
	return rows[0].OperationID, nil
}
func (r *Tenants) Claim(ctx context.Context, id uint, operation string) error {
	_, err := r.query(ctx).Exec("INSERT INTO tenant_restore_claims (tenant_id,operation_id,claimed_at) VALUES (?,?,?) ON CONFLICT (tenant_id) DO NOTHING", id, operation, time.Now().UTC().Unix())
	if err != nil {
		return err
	}
	held, err := r.RestoreClaim(ctx, id)
	if err != nil {
		return err
	}
	if held != operation {
		return domain.ErrRestoreInProgress
	}
	return nil
}
func (r *Tenants) ReleaseRestoreClaim(ctx context.Context, id uint, operation string) error {
	_, err := r.query(ctx).Model(&entities.RestoreClaim{}).Where("tenant_id = ? AND operation_id = ?", id, operation).Delete()
	return err
}
func (r *Tenants) ClaimedOperations(ctx context.Context) ([]string, error) {
	var rows []entities.RestoreClaim
	if err := r.query(ctx).Model(&entities.RestoreClaim{}).Order("tenant_id").Find(&rows); err != nil {
		return nil, err
	}
	out := make([]string, 0, len(rows))
	for _, row := range rows {
		out = append(out, row.OperationID)
	}
	return out, nil
}
