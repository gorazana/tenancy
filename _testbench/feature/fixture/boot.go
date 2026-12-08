package fixture

import (
	"strings"
	"testing"

	"app/bootstrap"
	"github.com/goravel/framework/contracts/foundation"
	"github.com/goravel/framework/database/driver"
	"github.com/gorazana/core/http/featuretest"
	"github.com/gorazana/core/module"
	tenancybrowsertest "github.com/gorazana/tenancy/testing/browsertest"
)

// Boot releases the framework's cached SQL connections before the test
// removes the directory containing its database.
func Boot(t *testing.T) foundation.Application {
	t.Helper()
	t.Cleanup(driver.CloseConnections)
	return bootstrap.Boot()
}

// Browser creates core's browser fixture with the installed packages'
// browser support, as the generated tests/browser/packages_test.go lists it
// (ADR-23 R59.6): tenancy's Configure and Seed (the synthetic tenant,
// created as System), then the identity provider's, last. It registers
// cleanup after BrowserFixture allocates its temporary database.
func Browser(t *testing.T) foundation.Application {
	t.Helper()
	packages := append([]featuretest.BrowserPackage{{Key: "tenancy", Configure: tenancybrowsertest.Configure, Seed: tenancybrowsertest.Seed}}, providerPackages()...)
	var configure []func(foundation.ApplicationBuilder) foundation.ApplicationBuilder
	for _, pkg := range packages {
		configure = append(configure, pkg.Configure)
	}
	app := featuretest.BrowserFixture(t, func() foundation.ApplicationBuilder {
		t.Cleanup(driver.CloseConnections)
		return bootstrap.Setup()
	}, configure...)
	featuretest.SeedBrowser(t, app, packages)
	return app
}

// InstallModulesCommand applies all modules as newly installed in this
// disposable fixture. Call after migrate, before any role or user seeding.
func InstallModulesCommand(t *testing.T, app foundation.Application) string {
	t.Helper()
	registry, err := module.Of(app)
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, descriptor := range registry.Modules() {
		keys = append(keys, descriptor.Manifest().Key)
	}
	return "modules:apply --installed=" + strings.Join(keys, ",")
}
