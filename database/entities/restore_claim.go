package entities

type RestoreClaim struct {
	TenantID    uint   `gorm:"column:tenant_id;primaryKey"`
	OperationID string `gorm:"column:operation_id"`
	ClaimedAt   int64  `gorm:"column:claimed_at"`
}

func (RestoreClaim) TableName() string { return "tenant_restore_claims" }
