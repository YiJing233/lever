package analytics

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
)

const (
	stateFormat    = 1
	maxStateBytes  = 64 * 1024
	idPrefix       = "lever_"
	noticeID       = "posthog_v1"
	cohortNew      = "new_instance"
	cohortExisting = "existing_instance"
)

// Preferences is the public host-level telemetry preference projection.
// The random instance identifier and daily markers remain private on disk.
type Preferences struct {
	Enabled    bool
	NoticeSeen bool
	Available  bool
}

type state struct {
	Format            int       `json:"format"`
	Enabled           bool      `json:"enabled"`
	NoticeSeen        bool      `json:"notice_seen"`
	CollectorNotice   string    `json:"collector_notice,omitempty"`
	ID                string    `json:"id,omitempty"`
	FirstActive       string    `json:"first_active,omitempty"`
	Day               string    `json:"day,omitempty"`
	Features          []Feature `json:"features,omitempty"`
	FirstSeen         string    `json:"first_seen,omitempty"`
	CohortOrigin      string    `json:"cohort_origin,omitempty"`
	FirstVersion      string    `json:"first_app_version,omitempty"`
	ActivatedFeatures []Feature `json:"activated_features,omitempty"`
	CoreDay           string    `json:"core_day,omitempty"`
	CoreFeatures      []Feature `json:"core_features,omitempty"`
}

func loadState(path string) (state, error) {
	initial := state{Format: stateFormat, Enabled: true}
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return initial, nil
	}
	if err != nil {
		return state{}, err
	}
	if len(raw) > maxStateBytes {
		return state{}, fmt.Errorf("analytics state exceeds %d bytes", maxStateBytes)
	}
	if err := json.Unmarshal(raw, &initial); err != nil {
		return state{}, err
	}
	if initial.Format != stateFormat {
		return state{}, fmt.Errorf("unsupported analytics state format %d", initial.Format)
	}
	if initial.CollectorNotice != "" && initial.CollectorNotice != noticeID {
		return state{}, fmt.Errorf("invalid analytics collector notice")
	}
	if initial.ID != "" {
		if !strings.HasPrefix(initial.ID, idPrefix) {
			return state{}, fmt.Errorf("invalid analytics identity prefix")
		}
		if _, err := uuid.Parse(strings.TrimPrefix(initial.ID, idPrefix)); err != nil {
			return state{}, fmt.Errorf("invalid analytics identity: %w", err)
		}
	}
	for _, date := range []string{initial.FirstActive, initial.Day, initial.FirstSeen, initial.CoreDay} {
		if date != "" {
			if _, err := time.Parse("2006-01-02", date); err != nil {
				return state{}, fmt.Errorf("invalid analytics date %q", date)
			}
		}
	}
	if len(initial.Features) > maxFeatureCount || len(initial.ActivatedFeatures) > maxFeatureCount || len(initial.CoreFeatures) > maxFeatureCount {
		return state{}, fmt.Errorf("analytics feature list exceeds bounds")
	}
	for _, feature := range slices.Concat(initial.Features, initial.ActivatedFeatures, initial.CoreFeatures) {
		if !feature.Valid() {
			return state{}, fmt.Errorf("invalid analytics feature %q", feature)
		}
	}
	if initial.CohortOrigin != "" && initial.CohortOrigin != cohortNew && initial.CohortOrigin != cohortExisting {
		return state{}, fmt.Errorf("invalid analytics cohort origin %q", initial.CohortOrigin)
	}
	if initial.FirstVersion != "" && initial.FirstVersion != "unknown" && !versionPattern.MatchString(initial.FirstVersion) {
		return state{}, fmt.Errorf("invalid analytics first version %q", initial.FirstVersion)
	}
	return initial, nil
}

func saveState(path string, value state) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".analytics-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}
