//go:build !testbench_defender

package fixture

import (
	"testing"

	"github.com/goravel/framework/contracts/foundation"
	"github.com/gorazana/core/http/featuretest"
	kernelscope "github.com/gorazana/core/kernel/scope"
)

// Without -tags testbench_defender these suites compile in an application
// with no Defender dependency (the alternative-provider profile). A scenario
// that needs the real identity provider fails here instead of being skipped:
// the Defender profile must compile with that tag.

// OperatorEmail is the synthetic installation operator's email; the
// synthetic provider needs no password.
const (
	OperatorEmail    = "operator@example.test"
	OperatorPassword = ""
)

const defenderBuild = "this scenario signs in through Defender's accounttest; the bench's Defender profile must compile with -tags testbench_defender"

func providerPackages() []featuretest.BrowserPackage { return nil }

// CaptureMail does nothing: the synthetic provider sends no mail.
func CaptureMail(foundation.Application) {}

func SignIn(t *testing.T, _ foundation.Application, _, _, _ string) *featuretest.Client {
	t.Helper()
	t.Fatal(defenderBuild)
	return nil
}

func Owner(t *testing.T, _ foundation.Application, _ kernelscope.TenantID, _, _, _ string) *featuretest.Client {
	t.Helper()
	t.Fatal(defenderBuild)
	return nil
}

func Accept(t *testing.T, _ foundation.Application, _, _, _ string) *featuretest.Client {
	t.Helper()
	t.Fatal(defenderBuild)
	return nil
}
