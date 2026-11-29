package providers

import (
	"github.com/goravel/framework/contracts/foundation"
	"github.com/gorazana/tenancy/domain"
)

// publicOriginConfig is the one composition point for public tenant URLs.
// APP_PORT is supplied only as a restricted local/development fallback.
func publicOriginConfig(app foundation.Application) domain.PublicOriginConfig {
	config := app.MakeConfig()
	return domain.PublicOriginConfig{AppURL: config.GetString("http.url"), Environment: config.GetString("app.env"),
		LocalPort: config.GetString("http.port"), Secure: config.GetBool("session.secure")}
}
