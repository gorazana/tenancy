package landlord

import (
	coredatabase "github.com/gorazana/core/database"
	"github.com/gorazana/core/facades"
)

// DetachLandlordAccounts preserves membership identifiers while moving account
// existence and status checks behind the installed identity provider. Core's
// migration helper retains the tenant foreign key, keys, indexes and triggers.
type DetachLandlordAccounts struct{}

func (*DetachLandlordAccounts) Signature() string {
	return "20261130000000_detach_landlord_accounts"
}

func (*DetachLandlordAccounts) Up() error {
	return coredatabase.DetachAccountForeignKeys(facades.Schema(), "tenant_landlord_access")
}

// A replacement provider may not own any SQL account table. Rolling back does
// not reintroduce the obsolete cross-provider foreign key.
func (*DetachLandlordAccounts) Down() error { return nil }
