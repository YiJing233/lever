package analytics

// Public capture-only ingestion credentials for the shared PostHog US Cloud
// project (ID 685522). Capture tokens can only append events; management keys
// (phx_/phs_) must never appear in application code, builds, or version control.
const (
	projectToken    = "phc_wUGQrsGajzL87CtoFEDvbSyc95NaES7Yw6B2bWY4ShNV"
	captureEndpoint = "https://us.i.posthog.com/i/v0/e"

	productName   = "lever"
	sourceApp     = "lever_app"
	schemaVersion = 1
	libName       = "lever-app"
)
