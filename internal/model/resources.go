package model

// ResourceSourceContribution declares a read-only plugin resource source that
// powers composer @ references and scoped `lever resources` CLI queries.
type ResourceSourceContribution struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	GroupLabel  string `json:"groupLabel,omitempty"`
	Driver      string `json:"driver,omitempty"`
	Command     string `json:"command,omitempty"`
	Skill       string `json:"skill,omitempty"`
}

// ResourceSourceInfo describes an enabled plugin resource source and its readiness.
type ResourceSourceInfo struct {
	ID             string         `json:"id"`
	PluginID       string         `json:"pluginId"`
	ContributionID string         `json:"contributionId"`
	Name           string         `json:"name"`
	Description    string         `json:"description,omitempty"`
	GroupLabel     string         `json:"groupLabel,omitempty"`
	Ready          bool           `json:"ready"`
	Reason         string         `json:"reason,omitempty"`
	Stats          map[string]any `json:"stats,omitempty" tstype:"{ [key: string]: unknown }"`
}

// ResourceQueryInput requests a bounded read-only listing or search from a resource source.
type ResourceQueryInput struct {
	Source string         `json:"source"`
	Query  string         `json:"query,omitempty"`
	Params map[string]any `json:"params,omitempty" tstype:"{ [key: string]: unknown }"`
	Limit  int            `json:"limit,omitempty"`
	Offset int            `json:"offset,omitempty"`
}

// ResourceItem is a compact match returned by a resource source query.
type ResourceItem struct {
	ID          string         `json:"id"`
	ItemID      string         `json:"itemId"`
	Source      string         `json:"source"`
	Title       string         `json:"title"`
	Description string         `json:"description,omitempty"`
	Summary     string         `json:"summary,omitempty"`
	URL         string         `json:"url,omitempty"`
	UpdatedAt   int64          `json:"updatedAt,omitempty"`
	Meta        map[string]any `json:"meta,omitempty" tstype:"{ [key: string]: unknown }"`
}

// ResourceQueryResult returns paginated matches from a resource source.
type ResourceQueryResult struct {
	Source    string         `json:"source"`
	Items     []ResourceItem `json:"items"`
	Total     int            `json:"total,omitempty"`
	HasMore   bool           `json:"hasMore,omitempty"`
	Untrusted bool           `json:"untrusted,omitempty"`
	Note      string         `json:"note,omitempty"`
}

// ResourceReadInput requests the paged text content of a single resource item.
type ResourceReadInput struct {
	ID     string `json:"id"`
	Offset int    `json:"offset,omitempty"`
	Limit  int    `json:"limit,omitempty"`
}

// ResourceDocument contains read-only content of a referenced or queried resource item.
type ResourceDocument struct {
	ID         string         `json:"id"`
	Source     string         `json:"source"`
	Title      string         `json:"title"`
	Text       string         `json:"text"`
	URL        string         `json:"url,omitempty"`
	UpdatedAt  int64          `json:"updatedAt,omitempty"`
	NextOffset int            `json:"nextOffset,omitempty"`
	Untrusted  bool           `json:"untrusted,omitempty"`
	Meta       map[string]any `json:"meta,omitempty" tstype:"{ [key: string]: unknown }"`
}

// ResourceReferenceGroup groups composer @ reference suggestions from one resource source.
type ResourceReferenceGroup struct {
	Source     string      `json:"source"`
	Label      string      `json:"label"`
	References []Reference `json:"references"`
}
