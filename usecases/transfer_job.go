package usecases

// TransferJob moves a tenant's data between databases in the background.
const TransferJob = "tenancy.database_transfer"

// TransferPayload is the tenant, the dropdown destination (or a recorded
// connection to resume) and the connection the tenant left from, so a
// repeated run never moves it twice.
type TransferPayload struct {
	Tenant      uint   `json:"tenant"`
	Destination string `json:"destination,omitempty"`
	Connection  string `json:"connection,omitempty"`
	From        string `json:"from"`
}
