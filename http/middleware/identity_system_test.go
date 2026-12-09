package middleware

import (
	"context"
	"testing"

	kernelscope "github.com/gorazana/core/kernel/scope"
)

// Open mode (ADR-23 R41, R59.7.4): the System actor is admitted with no
// account; anonymous is not.
func TestSignedInAdmitsSystemWithoutAccount(t *testing.T) {
	system := kernelscope.WithActor(context.Background(), kernelscope.Actor{Kind: kernelscope.System})
	if id, err := SignedInOperator(system); err != nil || id != 0 {
		t.Fatalf("system: %d, %v", id, err)
	}
	if _, err := SignedIn(context.Background()); err == nil {
		t.Fatal("anonymous admitted")
	}
}
