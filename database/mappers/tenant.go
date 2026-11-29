// Package mappers converts tenancy entities to and from domain types.
package mappers

import (
	"time"

	"github.com/gorazana/tenancy/database/entities"
	"github.com/gorazana/tenancy/domain"
)

func TenantToDomain(t *entities.Tenant) *domain.Tenant {
	if t == nil {
		return nil
	}
	return &domain.Tenant{TierCode: t.TierCode, TierActive: t.TierActive, LicenseStatus: t.LicenseStatus, LicenseStartsAt: t.LicenseStartsAt, LicenseEndsAt: t.LicenseEndsAt, ArchivedAt: t.ArchivedAt, ID: t.ID, Name: t.Name, Slug: t.Slug, Status: t.Status, Connection: t.Connection, Version: t.Version, PendingConnection: t.PendingConnection, CleanupConnection: t.CleanupConnection, Purpose: t.Purpose}
}

func TiersToDomain(rows []entities.Tier) []domain.Tier {
	result := make([]domain.Tier, 0, len(rows))
	for _, t := range rows {
		result = append(result, TierToDomain(t))
	}
	return result
}

func TierToDomain(t entities.Tier) domain.Tier {
	return domain.Tier{Code: t.Code, Name: t.Name, Description: t.Description, Active: t.Active}
}

func TierToEntity(code, name, description string, active bool) entities.Tier {
	return entities.Tier{Code: code, Name: name, Description: description, Active: active}
}

func OperatorToDomain(o entities.Operator) domain.Operator {
	return domain.Operator{UserID: o.ID, Name: o.Name, Email: o.Email}
}

// DomainToDomain reads one stored tenant domain.
func DomainToDomain(d entities.Domain) domain.Domain {
	return domain.Domain{Host: d.Host, Primary: d.IsPrimary}
}

// ProfileToDomain reads a stored profile; updated_at 0 means never saved.
func ProfileToDomain(p entities.Profile) domain.Profile {
	result := domain.Profile{Address: p.Address, City: p.City, Region: p.Region, PostalCode: p.PostalCode, Country: p.Country, Phone: p.Phone, Email: p.Email, Website: p.Website, Contact: p.Contact, Motto: p.Motto, LogoPath: p.LogoPath}
	if p.UpdatedAt > 0 {
		at := time.Unix(p.UpdatedAt, 0).UTC()
		result.UpdatedAt = &at
	}
	return result
}

// ProfileDetails are the editable profile columns (logo and timestamp excluded).
func ProfileDetails(p domain.Profile) map[string]any {
	return map[string]any{"address": p.Address, "city": p.City, "region": p.Region, "postal_code": p.PostalCode, "country": p.Country, "phone": p.Phone, "email": p.Email, "website": p.Website, "contact": p.Contact, "motto": p.Motto}
}

func ProfileToEntity(tenantID uint, p domain.Profile, updatedAt int64) *entities.Profile {
	return &entities.Profile{TenantID: tenantID, Address: p.Address, City: p.City, Region: p.Region, PostalCode: p.PostalCode, Country: p.Country, Phone: p.Phone, Email: p.Email, Website: p.Website, Contact: p.Contact, Motto: p.Motto, LogoPath: p.LogoPath, UpdatedAt: updatedAt}
}

func DatabaseToDomain(d entities.Database) domain.Database {
	return domain.Database{ID: d.ID, Server: d.Server, Connection: d.Connection, Engine: d.Engine, Location: d.Location, CreatedAt: time.Unix(d.CreatedAt, 0).UTC()}
}

func DatabaseToEntity(d domain.Database) *entities.Database {
	return &entities.Database{ID: d.ID, Server: d.Server, Connection: d.Connection, Engine: d.Engine, Location: d.Location, CreatedAt: d.CreatedAt.Unix()}
}
