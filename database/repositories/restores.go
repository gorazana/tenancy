package repositories

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"github.com/goravel/framework/contracts/database/orm"
	corecontracts "github.com/gorazana/core/contracts"
	"github.com/gorazana/tenancy/database/entities"
	"github.com/gorazana/tenancy/database/mappers"
	"github.com/gorazana/tenancy/domain"
)

func restoreSlug(operation string) string {
	sum := sha256.Sum256([]byte(operation))
	return "restore-" + hex.EncodeToString(sum[:24])
}
func (r *Tenants) RestoreTenant(ctx context.Context, operation string, actor uint, create bool) (*domain.Tenant, error) {
	if operation == "" || actor == 0 {
		return nil, domain.ErrInvalid
	}
	account, exists, err := r.account(ctx, actor)
	if err != nil {
		return nil, err
	}
	if !exists || account.Status != "active" {
		return nil, domain.ErrForbidden
	}
	var result *domain.Tenant
	err = r.transaction(ctx, func(tx orm.Query) error {
		var rows []entities.Tenant
		if err := tx.Model(&entities.Tenant{}).Where("slug = ?", restoreSlug(operation)).Limit(1).Find(&rows); err != nil {
			return err
		}
		if len(rows) > 0 {
			row := rows[0]
			permitted, err := tx.Model(&entities.Membership{}).Where("tenant_id = ? AND user_id = ?", row.ID, actor).Exists()
			if err != nil {
				return err
			}
			if !permitted || row.Name != "Backup restore "+operation {
				return domain.ErrConflict
			}
			result = mappers.TenantToDomain(&row)
			return nil
		}
		if !create {
			return corecontracts.ErrRestoreTargetMissing
		}
		row := entities.Tenant{Name: "Backup restore " + operation, Slug: restoreSlug(operation), Status: domain.StatusSuspended, Connection: r.shared, Version: 1, LicenseStatus: domain.LicenseActive}
		if err := tx.Create(&row); err != nil {
			return conflict(err)
		}
		if err := tx.Create(&entities.Membership{TenantID: row.ID, UserID: actor}); err != nil {
			return err
		}
		result = mappers.TenantToDomain(&row)
		return nil
	})
	return result, err
}
func (r *Tenants) DeleteRestoreTenant(ctx context.Context, id uint, operation string) error {
	return r.transaction(ctx, func(tx orm.Query) error {
		var rows []entities.Tenant
		if err := tx.Model(&entities.Tenant{}).Where("id = ? AND slug = ?", id, restoreSlug(operation)).Find(&rows); err != nil {
			return err
		}
		if len(rows) == 0 {
			return nil
		}
		row := rows[0]
		if row.Status != domain.StatusSuspended || row.PendingConnection != "" || row.CleanupConnection != "" || row.Connection != r.shared || row.Name != "Backup restore "+operation {
			return errors.New("only an unpublished operation-owned restore tenant may be removed")
		}
		if _, err := tx.Model(&entities.Tenant{}).Where("id = ? AND status = ?", id, domain.StatusSuspended).Delete(); err != nil {
			return err
		}
		// Rows/files were removed before this rollback-only metadata operation.
		// Retire the fence atomically with the operation-owned tenant so a kill
		// between metadata deletion and WithTarget's release cannot orphan it.
		_, err := tx.Model(&entities.RestoreClaim{}).Where("tenant_id = ? AND operation_id = ?", id, operation).Delete()
		return err
	})
}
