//go:build testbench_defender

package fixture

import (
	"testing"

	"github.com/goravel/framework/contracts/foundation"
	corecontracts "github.com/gorazana/core/contracts"
	"github.com/gorazana/core/http/featuretest"
	kernelscope "github.com/gorazana/core/kernel/scope"
	"github.com/gorazana/defender/testing/accounttest"
	defenderbrowsertest "github.com/gorazana/defender/testing/browsertest"
)

// The bench's Defender profile compiles these suites with
// -tags testbench_defender: sign-in with the real identity provider belongs
// to Defender's own test packages (ADR-23 R59.4 case 2, R59.6 §3), and the
// alternative-provider application must not depend on Defender.

// OperatorEmail and OperatorPassword are the installation operator that
// Defender's browser seed creates.
const (
	OperatorEmail    = defenderbrowsertest.LandlordEmail
	OperatorPassword = defenderbrowsertest.Password
)

func providerPackages() []featuretest.BrowserPackage {
	return []featuretest.BrowserPackage{{Key: "defender", Configure: defenderbrowsertest.Configure, Seed: defenderbrowsertest.Seed}}
}

// CaptureMail keeps the mail the application sends, where accounttest reads
// invitation links from (Defender's browsertest mail capture).
func CaptureMail(app foundation.Application) {
	app.Instance(corecontracts.MailerBinding, &defenderbrowsertest.Mail{})
}

// SignIn signs an existing account in through Defender's own sign-in route.
func SignIn(t *testing.T, app foundation.Application, host, email, password string) *featuretest.Client {
	t.Helper()
	return accounttest.SignIn(t, app, host, email, password)
}

// Owner invites email as owner of tenant through security.Accounts, accepts
// the invitation through Defender's accept route choosing password, and
// returns a client signed in on host.
func Owner(t *testing.T, app foundation.Application, tenant kernelscope.TenantID, host, email, password string) *featuretest.Client {
	t.Helper()
	return accounttest.Owner(t, app, tenant, host, email, password)
}

// Accept accepts the pending invitation for email, found in captured mail,
// through Defender's accept route choosing password, and returns a client
// signed in on host.
func Accept(t *testing.T, app foundation.Application, host, email, password string) *featuretest.Client {
	t.Helper()
	return accounttest.Accept(t, app, host, email, password)
}
