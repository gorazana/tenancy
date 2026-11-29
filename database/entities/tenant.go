// Package entities are tenancy's landlord tables as Goravel ORM records.
// Each declares its exact table with TableName (Goravel convention).
package entities

import "time"

type Tenant struct {
	ID                uint       `gorm:"column:id;primaryKey"`
	Name              string     `gorm:"column:name"`
	Slug              string     `gorm:"column:slug;uniqueIndex"`
	Status            string     `gorm:"column:status"`
	Connection        string     `gorm:"column:connection"`
	Version           uint64     `gorm:"column:version"`
	PendingConnection string     `gorm:"column:pending_connection"`
	CleanupConnection string     `gorm:"column:cleanup_connection"`
	TierCode          string     `gorm:"column:tier_code"`
	LicenseStatus     string     `gorm:"column:license_status"`
	LicenseStartsAt   *time.Time `gorm:"column:license_starts_at"`
	LicenseEndsAt     *time.Time `gorm:"column:license_ends_at"`
	ArchivedAt        *time.Time `gorm:"column:archived_at"`
	Purpose           string     `gorm:"column:purpose"`
	// TierActive is not stored: lookups join it from tenant_tiers.
	TierActive bool `gorm:"-"`
}

func (Tenant) TableName() string { return "tenants" }

// TenantWithTier is a tenant read together with its joined tier state
// (tier_enabled is COALESCE(tenant_tiers.active, FALSE)).
type TenantWithTier struct {
	Tenant      `gorm:"embedded"`
	TierEnabled bool `gorm:"column:tier_enabled"`
}

type Domain struct {
	Host      string `gorm:"column:host;primaryKey"`
	TenantID  uint   `gorm:"column:tenant_id;index"`
	IsPrimary bool   `gorm:"column:is_primary"`
}

func (Domain) TableName() string { return "tenant_domains" }

type Membership struct {
	TenantID uint `gorm:"column:tenant_id;primaryKey;autoIncrement:false"`
	UserID   uint `gorm:"column:user_id;primaryKey;autoIncrement:false"`
}

func (Membership) TableName() string { return "tenant_landlord_access" }

type DatabaseClaim struct {
	Connection string `gorm:"column:connection;primaryKey"`
	TenantID   uint   `gorm:"column:tenant_id;index"`
}

func (DatabaseClaim) TableName() string { return "tenant_database_claims" }

type Tier struct {
	Code        string `gorm:"column:code;primaryKey"`
	Name        string `gorm:"column:name"`
	Description string `gorm:"column:description"`
	Active      bool   `gorm:"column:active"`
}

func (Tier) TableName() string { return "tenant_tiers" }

type TierServer struct {
	TierCode string `gorm:"column:tier_code;primaryKey"`
	Server   string `gorm:"column:server"`
}

func (TierServer) TableName() string { return "tenant_tier_servers" }

// Profile stores a tenant's contact details; updated_at is Unix seconds.
type Profile struct {
	TenantID   uint   `gorm:"column:tenant_id;primaryKey;autoIncrement:false"`
	Address    string `gorm:"column:address"`
	City       string `gorm:"column:city"`
	Region     string `gorm:"column:region"`
	PostalCode string `gorm:"column:postal_code"`
	Country    string `gorm:"column:country"`
	Phone      string `gorm:"column:phone"`
	Email      string `gorm:"column:email"`
	Website    string `gorm:"column:website"`
	Contact    string `gorm:"column:contact"`
	Motto      string `gorm:"column:motto"`
	LogoPath   string `gorm:"column:logo_path"`
	UpdatedAt  int64  `gorm:"column:updated_at;autoUpdateTime:false"`
}

func (Profile) TableName() string { return "tenant_profiles" }

// Database records an isolated tenant database; created_at is Unix seconds.
type Database struct {
	ID         string `gorm:"column:id;primaryKey"`
	Server     string `gorm:"column:server"`
	Connection string `gorm:"column:connection"`
	Engine     string `gorm:"column:engine"`
	Location   string `gorm:"column:location"`
	CreatedAt  int64  `gorm:"column:created_at;autoCreateTime:false"`
}

func (Database) TableName() string { return "tenant_databases" }

// Operator is a read-only projection of the landlord users table (owned by
// access) for membership checks and operator listings; tenancy never writes it.
type Operator struct {
	ID     uint    `gorm:"column:id;primaryKey"`
	Name   string  `gorm:"column:name"`
	Email  string  `gorm:"column:email"`
	Status *string `gorm:"column:status"`
}

func (Operator) TableName() string { return "users" }
