package browsertest

import (
	"testing"

	"github.com/gorazana/core/http/featuretest"
)

// The seam has exactly the signatures the generated packages_test.go uses
// (ADR-23 R59.6 §1).
func TestBrowserPackageSignatures(t *testing.T) {
	entry := featuretest.BrowserPackage{Key: "tenancy", Configure: Configure, Seed: Seed}
	if entry.Configure == nil || entry.Seed == nil || entry.Configure(nil) != nil {
		t.Fatal("browsertest seam is incomplete")
	}
}
