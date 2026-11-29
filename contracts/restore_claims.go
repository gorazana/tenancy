package contracts

import "context"

// RestoreClaims is the restore and administration consumers' durable fence.
// Call Claim/Release and check Claimed while holding the tenant operation lock.
type RestoreClaims interface {
	Claim(context.Context, uint, string) error
	ReleaseRestoreClaim(context.Context, uint, string) error
	RestoreClaim(context.Context, uint) (string, error)
	ClaimedOperations(context.Context) ([]string, error)
}
