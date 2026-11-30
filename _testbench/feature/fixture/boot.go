package fixture

import (
	"testing"

	"app/bootstrap"
	"github.com/goravel/framework/contracts/foundation"
	"github.com/goravel/framework/database/driver"
	"github.com/gorazana/core/http/featuretest"
)

// Boot releases the framework's cached SQL connections before the test
// removes the directory containing its database.
func Boot(t *testing.T) foundation.Application {
	t.Helper()
	t.Cleanup(driver.CloseConnections)
	return bootstrap.Boot()
}

// Browser registers cleanup after BrowserFixture allocates its temporary database.
func Browser(t *testing.T) foundation.Application {
	t.Helper()
	return featuretest.BrowserFixture(t, func() foundation.ApplicationBuilder {
		t.Cleanup(driver.CloseConnections)
		return bootstrap.Setup()
	})
}
