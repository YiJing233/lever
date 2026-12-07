package model

// AnalyticsPreferences reports host-level optional telemetry preferences.
type AnalyticsPreferences struct {
	Enabled    bool `json:"enabled"`
	NoticeSeen bool `json:"noticeSeen"`
	Available  bool `json:"available"`
}
