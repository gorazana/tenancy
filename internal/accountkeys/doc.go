// Package accountkeys is Tenancy's own copy of the account foreign-key
// detach for its installation migration 20261130000000_detach_landlord_accounts
// (ADR-23 R60.4): core removed DetachAccountForeignKeys from its API in
// step 15, and each package that needs it keeps its own copy.
package accountkeys
