package remote

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"

	"lever/internal/model"
	"lever/internal/provider"
)

const (
	peerUsageProbeTimeout        = 8 * time.Second
	peerUsageProbeRefreshTimeout = 25 * time.Second
	peerUsageLocalTimeout        = 8 * time.Second
	peerUsageLocalRefreshTimeout = 20 * time.Second
)

// PeerProviderUsage is the sanitized subscription-quota view exposed to paired
// clients. It intentionally omits executable paths, config paths, and raw CLI errors.
type PeerProviderUsage struct {
	ProviderID  string              `json:"providerId"`
	ProviderIDs []string            `json:"providerIds,omitempty"`
	Name        string              `json:"name"`
	Type        string              `json:"type"`
	PluginID    string              `json:"pluginId,omitempty"`
	Windows     []model.UsageWindow `json:"windows"`
	SampledAt   string              `json:"sampledAt,omitempty"`
	Stale       bool                `json:"stale,omitempty"`
	Notice      string              `json:"notice,omitempty"` // "last_reading" | "read_failed"
}

// PeerUsageOverview combines deduplicated subscription quota windows with the
// host's Today / 7d local usage quick summary in a single peer round-trip.
type PeerUsageOverview struct {
	Subscriptions []PeerProviderUsage           `json:"subscriptions"`
	Local         *model.LocalStatsQuickSummary `json:"local,omitempty"`
	FetchedAt     string                        `json:"fetchedAt"`
}

type usageSourceGroup struct {
	primary     model.ProviderInfo
	providerIDs []string
}

type usageProfileKey struct {
	providerType string
	path         string
	configKey    string
}

func deduplicateUsageSources(items []model.ProviderInfo) []usageSourceGroup {
	var groups []usageSourceGroup
	indexByKey := make(map[usageProfileKey]int)
	for _, info := range items {
		if !info.Enabled || !info.Available || !info.Installed || !info.ReportsUsage {
			continue
		}
		configKey := info.ConfigPath
		if configKey == "" {
			if info.Type == "antigravity" && info.Auth == "cli" {
				configKey = "local"
			} else {
				configKey = info.ID
			}
		}
		key := usageProfileKey{
			providerType: info.Type,
			path:         info.Path,
			configKey:    configKey,
		}
		if idx, exists := indexByKey[key]; exists {
			groups[idx].providerIDs = append(groups[idx].providerIDs, info.ID)
			continue
		}
		indexByKey[key] = len(groups)
		groups = append(groups, usageSourceGroup{
			primary:     info,
			providerIDs: []string{info.ID},
		})
	}
	return groups
}

func (q *peerRequest) usageOverview(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	a := q.host.App
	refreshParam := r.URL.Query().Get("refresh")
	refresh := refreshParam == "true" || refreshParam == "1"
	tz := r.URL.Query().Get("tz")

	probeTimeout := peerUsageProbeTimeout
	localTimeout := peerUsageLocalTimeout
	if refresh {
		probeTimeout = peerUsageProbeRefreshTimeout
		localTimeout = peerUsageLocalRefreshTimeout
	}

	providers, err := a.Providers(ctx, false)
	if err != nil {
		return nil, err
	}
	sources := deduplicateUsageSources(providers)

	slots := make([]*PeerProviderUsage, len(sources))
	var localSummary *model.LocalStatsQuickSummary
	var wg sync.WaitGroup

	wg.Add(1)
	go func() {
		defer wg.Done()
		lCtx, cancel := context.WithTimeout(ctx, localTimeout)
		defer cancel()
		if sum, sumErr := a.LocalStatsSummaryRefresh(lCtx, tz, refresh); sumErr == nil {
			localSummary = sum
		}
	}()

	now := time.Now()
	for i, src := range sources {
		wg.Add(1)
		go func(idx int, group usageSourceGroup) {
			defer wg.Done()
			pCtx, cancel := context.WithTimeout(ctx, probeTimeout)
			defer cancel()
			usage, usageErr := a.ProviderUsage(pCtx, group.primary.ID, refresh)
			if usageErr != nil {
				if errors.Is(usageErr, provider.ErrUsageUnsupported) || provider.IsExecutableMissing(usageErr) {
					return
				}
				slots[idx] = &PeerProviderUsage{
					ProviderID:  group.primary.ID,
					ProviderIDs: group.providerIDs,
					Name:        group.primary.Name,
					Type:        group.primary.Type,
					PluginID:    group.primary.PluginID,
					Windows:     []model.UsageWindow{},
					Stale:       true,
					Notice:      "read_failed",
				}
				return
			}
			if usage == nil {
				return
			}
			live := provider.LiveUsageWindows(usage.Windows, now)
			if len(live) == 0 {
				return
			}
			notice := ""
			if usage.Stale {
				notice = "last_reading"
			}
			slots[idx] = &PeerProviderUsage{
				ProviderID:  group.primary.ID,
				ProviderIDs: group.providerIDs,
				Name:        group.primary.Name,
				Type:        group.primary.Type,
				PluginID:    group.primary.PluginID,
				Windows:     live,
				SampledAt:   usage.SampledAt,
				Stale:       usage.Stale,
				Notice:      notice,
			}
		}(i, src)
	}
	wg.Wait()

	subs := make([]PeerProviderUsage, 0, len(slots))
	for _, slot := range slots {
		if slot != nil {
			subs = append(subs, *slot)
		}
	}

	return &PeerUsageOverview{
		Subscriptions: subs,
		Local:         localSummary,
		FetchedAt:     time.Now().UTC().Format(time.RFC3339),
	}, nil
}
