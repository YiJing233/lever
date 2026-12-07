package analytics

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"path/filepath"
	"regexp"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"
)

const queueCapacity = 128

var versionPattern = regexp.MustCompile(`^v?\d+\.\d+\.\d+(?:[-+][A-Za-z0-9.-]+)?$`)

// Options configures host-level telemetry during application bootstrap.
// Endpoint, Token, Client, and Now are intended for isolated tests.
type Options struct {
	Version          string
	Packaged         bool
	Development      bool
	DataDir          string
	StatePath        string
	ExistingInstance bool
	Endpoint         string
	Token            string
	Client           *http.Client
	Now              func() time.Time
}

type queuedEvent struct {
	event      event
	generation uint64
}

// Service manages consent state, bounded async delivery, and allowlisted events.
type Service struct {
	mu               sync.Mutex
	state            state
	path             string
	version          string
	token            string
	endpoint         string
	existingInstance bool
	available        bool
	closed           bool
	opened           bool
	preferenceDirty  bool
	generation       uint64
	sendContext      context.Context
	cancelSends      context.CancelFunc
	stop             context.Context
	cancelStop       context.CancelFunc
	queue            chan queuedEvent
	done             chan struct{}
	client           *http.Client
	nowFn            func() time.Time
}

// Open initializes telemetry for the local backend. Non-packaged builds,
// development runs, and invalid version strings stay disabled without touching
// state files or opening network connections.
func Open(opts Options) (*Service, error) {
	available := opts.Packaged && !opts.Development && versionPattern.MatchString(opts.Version)
	statePath := opts.StatePath
	if statePath == "" && opts.DataDir != "" {
		statePath = filepath.Join(opts.DataDir, "analytics.json")
	}
	if statePath == "" {
		available = false
	}

	s := &Service{
		version:          opts.Version,
		token:            opts.Token,
		endpoint:         opts.Endpoint,
		path:             statePath,
		existingInstance: opts.ExistingInstance,
		available:        available,
		state:            state{Format: stateFormat, Enabled: available, NoticeSeen: !available},
		queue:            make(chan queuedEvent, queueCapacity),
		done:             make(chan struct{}),
		client:           opts.Client,
		nowFn:            opts.Now,
	}
	if s.token == "" {
		s.token = projectToken
	}
	if s.endpoint == "" {
		s.endpoint = captureEndpoint
	}
	if s.client == nil {
		s.client = &http.Client{Timeout: sendTimeout}
	}
	if s.nowFn == nil {
		s.nowFn = func() time.Time { return time.Now().UTC() }
	}

	var loadErr error
	if s.available {
		loaded, err := loadState(s.path)
		if err != nil {
			// Fail closed so a corrupt analytics file never blocks app startup.
			s.available = false
			s.state = state{Format: stateFormat, Enabled: false, NoticeSeen: true}
			loadErr = fmt.Errorf("load analytics state: %w", err)
		} else {
			if loaded.Enabled && loaded.CollectorNotice != noticeID {
				loaded.NoticeSeen = false
			}
			s.state = loaded
		}
	}

	s.stop, s.cancelStop = context.WithCancel(context.Background())
	s.sendContext, s.cancelSends = context.WithCancel(s.stop)
	go s.work()
	return s, loadErr
}

// Preferences returns the safe host-level telemetry state for UI display.
func (s *Service) Preferences() Preferences {
	if s == nil {
		return Preferences{NoticeSeen: true}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	avail := s.available && !s.closed
	return Preferences{
		Enabled:    avail && s.state.Enabled,
		NoticeSeen: !avail || s.state.NoticeSeen,
		Available:  avail,
	}
}

// SetEnabled updates telemetry consent and marks the disclosure notice seen.
// Any transition increments generation, cancels in-flight sends, and drains
// queued events before persisting the new state.
func (s *Service) SetEnabled(enabled bool) (Preferences, error) {
	if s == nil {
		return Preferences{NoticeSeen: true}, fmt.Errorf("analytics is unavailable")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return Preferences{NoticeSeen: true}, fmt.Errorf("analytics is closed")
	}
	if !s.available {
		return Preferences{Enabled: false, NoticeSeen: true, Available: false}, nil
	}
	next := s.state
	if next.Enabled == enabled && next.NoticeSeen && next.CollectorNotice == noticeID && !s.preferenceDirty {
		return Preferences{Enabled: enabled, NoticeSeen: true, Available: true}, nil
	}
	next.Enabled = enabled
	next.NoticeSeen = true
	next.CollectorNotice = noticeID
	if enabled && next.ID == "" {
		next.ID = idPrefix + uuid.NewString()
	}

	s.generation++
	s.cancelSends()
	s.sendContext, s.cancelSends = context.WithCancel(s.stop)
	s.drainLocked()

	if err := saveState(s.path, next); err != nil {
		s.state.Enabled = false
		s.state.NoticeSeen = true
		s.preferenceDirty = true
		return Preferences{Enabled: false, NoticeSeen: true, Available: true}, err
	}
	s.state = next
	s.preferenceDirty = false
	slog.Info("analytics_preferences_updated", "enabled", enabled)
	return Preferences{Enabled: enabled, NoticeSeen: true, Available: true}, nil
}

// RecordAppOpened records the first authenticated UI open per backend process.
func (s *Service) RecordAppOpened(surface Surface) {
	if s == nil || (surface != SurfaceDesktop && surface != SurfaceWeb) {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.collectingLocked() || s.opened {
		return
	}
	now := s.nowFn().UTC()
	if !s.observeLocked(now) {
		return
	}
	s.opened = true
	s.enqueueLocked(s.newEvent("lever_app_opened", eventData{Surface: surface}, now))
}

// RecordFeatureUse records one allowlisted feature interaction.
func (s *Service) RecordFeatureUse(feature Feature, operation string, trigger Trigger, surface Surface) {
	if s == nil || !feature.Valid() || !validOperation(operation) || !trigger.Valid() {
		return
	}
	if surface != "" && !surface.Valid() {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.collectingLocked() {
		return
	}
	now := s.nowFn().UTC()
	data := eventData{
		Feature:   feature,
		Operation: operation,
		Trigger:   trigger,
		Surface:   surface,
	}
	if trigger == TriggerUser {
		s.trackUserUseLocked(feature, data, now)
		return
	}
	if !s.observeLocked(now) {
		return
	}
	data.Feature = feature
	s.enqueueLocked(s.newEvent("lever_feature_used", data, now))
}

// RecordCoreWork marks a completed user core-value action (such as saving a note).
func (s *Service) RecordCoreWork(feature Feature, operation string, surface Surface) {
	if s == nil || !feature.Valid() || !validOperation(operation) {
		return
	}
	if surface != "" && !surface.Valid() {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.collectingLocked() {
		return
	}
	now := s.nowFn().UTC()
	if !s.trackUserUseLocked(feature, eventData{Operation: operation, Trigger: TriggerUser, Surface: surface}, now) {
		return
	}
	if feature.coreActivation() {
		s.recordActivationLocked(feature, now)
	}
}

// StartRun registers one admitted provider execution and returns a handle for
// its terminal event.
func (s *Service) StartRun(spec RunSpec) Run {
	if s == nil || !spec.Feature.Valid() || !spec.Runtime.Valid() || !spec.Trigger.Valid() || !spec.Mode.Valid() || !spec.Delivery.Valid() {
		return Run{}
	}
	if spec.Surface != "" && !spec.Surface.Valid() {
		return Run{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.collectingLocked() {
		return Run{}
	}
	now := s.nowFn().UTC()
	modelName := SanitizeModel(spec.Model)
	handoff := spec.Handoff
	retryCount := max(spec.AutoRetryCount, 0)
	r := Run{
		service:        s,
		generation:     s.generation,
		id:             uuid.NewString(),
		feature:        spec.Feature,
		runtime:        spec.Runtime,
		model:          modelName,
		trigger:        spec.Trigger,
		surface:        spec.Surface,
		mode:           spec.Mode,
		delivery:       spec.Delivery,
		handoff:        handoff,
		autoRetryCount: retryCount,
		started:        now,
		once:           &sync.Once{},
	}
	data := eventData{
		Feature:        r.feature,
		Operation:      "run",
		Runtime:        r.runtime,
		Model:          r.model,
		Trigger:        r.trigger,
		Surface:        r.surface,
		Mode:           r.mode,
		Delivery:       r.delivery,
		Handoff:        &handoff,
		AutoRetryCount: &retryCount,
		RunID:          r.id,
	}
	if r.trigger == TriggerUser {
		if !s.trackUserUseLocked(r.feature, data, now) {
			return Run{}
		}
	} else {
		if !s.observeLocked(now) {
			return Run{}
		}
		s.enqueueLocked(s.newEvent("lever_feature_used", data, now))
	}
	return r
}

func (s *Service) recordRun(r Run, outcome Outcome, autoRetryCount int, code ErrorCode) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.collectingLocked() || r.generation != s.generation {
		return
	}
	now := s.nowFn().UTC()
	duration := max(now.Sub(r.started).Milliseconds(), 0)
	handoff := r.handoff
	retryCount := max(autoRetryCount, 0)
	data := eventData{
		Feature:        r.feature,
		Operation:      "run",
		Runtime:        r.runtime,
		Model:          r.model,
		Trigger:        r.trigger,
		Surface:        r.surface,
		Mode:           r.mode,
		Delivery:       r.delivery,
		Handoff:        &handoff,
		Outcome:        outcome,
		DurationMS:     &duration,
		AutoRetryCount: &retryCount,
		RunID:          r.id,
	}
	name := "lever_run_ended"
	switch outcome {
	case OutcomeCompleted:
		name = "lever_run_completed"
	case OutcomeFailed:
		name = "lever_run_failed"
		if code == "" {
			code = ErrorUnknown
		}
		data.ErrorCode = code
	}
	s.enqueueLocked(s.newEvent(name, data, now))
	if outcome == OutcomeCompleted && r.trigger == TriggerUser && r.feature.coreActivation() {
		s.recordActivationLocked(r.feature, now)
	}
}

// ActionCompleted records a discrete milestone action.
func (s *Service) ActionCompleted(action Action) {
	if s == nil {
		return
	}
	feature, ok := action.feature()
	if !ok {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.collectingLocked() {
		return
	}
	now := s.nowFn().UTC()
	if !s.observeLocked(now) {
		return
	}
	s.enqueueLocked(s.newEvent("lever_action_completed", eventData{
		Feature: feature,
		Action:  action,
	}, now))
}

// SettingChanged records an allowlisted UI/runtime preference change.
func (s *Service) SettingChanged(name, value string) {
	if s == nil || !ValidSetting(name, value) {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.collectingLocked() {
		return
	}
	now := s.nowFn().UTC()
	if !s.observeLocked(now) {
		return
	}
	s.enqueueLocked(s.newEvent("lever_settings_changed", eventData{
		SettingName:  name,
		SettingValue: value,
	}, now))
}

// RecordAPIError records a classified HTTP API failure for an allowlisted operation.
func (s *Service) RecordAPIError(operation string, feature Feature, statusCode int, code ErrorCode) {
	if s == nil || !validOperation(operation) || statusCode < 400 || statusCode > 599 {
		return
	}
	if feature != "" && !feature.Valid() {
		return
	}
	if code == "" {
		code = ClassifyHTTPStatus(statusCode)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.collectingLocked() {
		return
	}
	now := s.nowFn().UTC()
	if !s.observeLocked(now) {
		return
	}
	s.enqueueLocked(s.newEvent("lever_app_error", eventData{
		ErrorSource: ErrorSourceAPI,
		ErrorCode:   code,
		StatusCode:  statusCode,
		Operation:   operation,
		Feature:     feature,
	}, now))
}

// RecordFrontendError records a fixed frontend error category without messages or stacks.
func (s *Service) RecordFrontendError(kind ErrorCode) {
	if s == nil || !kind.ValidFrontend() {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.collectingLocked() {
		return
	}
	now := s.nowFn().UTC()
	if !s.observeLocked(now) {
		return
	}
	s.enqueueLocked(s.newEvent("lever_app_error", eventData{
		ErrorSource: ErrorSourceFrontend,
		ErrorCode:   kind,
	}, now))
}

// RecordPanic records a recovered HTTP handler panic without stack traces.
func (s *Service) RecordPanic(operation string) {
	if s == nil {
		return
	}
	if !validOperation(operation) {
		operation = "unknown"
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.collectingLocked() {
		return
	}
	now := s.nowFn().UTC()
	if !s.observeLocked(now) {
		return
	}
	s.enqueueLocked(s.newEvent("lever_app_error", eventData{
		ErrorSource: ErrorSourcePanic,
		ErrorCode:   ErrorInternal,
		StatusCode:  http.StatusInternalServerError,
		Operation:   operation,
	}, now))
}

// Close stops background delivery, cancels in-flight HTTP requests, and waits
// at most one second for the worker goroutine to exit.
func (s *Service) Close() {
	if s == nil {
		return
	}
	s.mu.Lock()
	if !s.closed {
		s.closed = true
		s.cancelSends()
		s.cancelStop()
	}
	s.mu.Unlock()

	select {
	case <-s.done:
	case <-time.After(time.Second):
		slog.Warn("analytics_close_timed_out")
	}
}

func (s *Service) collectingLocked() bool {
	return s.available && !s.closed && s.state.Enabled && s.state.NoticeSeen && s.state.ID != ""
}

func (s *Service) observeLocked(now time.Time) bool {
	if s.state.FirstSeen != "" {
		return true
	}
	next := s.state
	next.FirstSeen = now.Format("2006-01-02")
	if s.existingInstance {
		next.CohortOrigin = cohortExisting
		next.FirstVersion = "unknown"
	} else {
		next.CohortOrigin = cohortNew
		next.FirstVersion = s.version
	}
	if !s.persistLocked(next) {
		return false
	}
	s.enqueueLocked(s.newEvent("lever_app_first_seen", eventData{}, now))
	return true
}

func (s *Service) trackUserUseLocked(feature Feature, data eventData, now time.Time) bool {
	if !s.observeLocked(now) {
		return false
	}
	day := now.Format("2006-01-02")
	next := s.state
	changed := false
	emitFirstActive := false
	emitActiveDay := false
	emitFeatureActive := false

	if next.FirstActive == "" {
		next.FirstActive = day
		changed = true
		if next.CohortOrigin == cohortNew {
			emitFirstActive = true
		}
	}
	if next.Day != day {
		next.Day = day
		next.Features = nil
		changed = true
		emitActiveDay = true
	}
	if !slices.Contains(next.Features, feature) {
		next.Features = append(slices.Clone(next.Features), feature)
		changed = true
		emitFeatureActive = true
	}
	if changed && !s.persistLocked(next) {
		return false
	}
	if emitFirstActive {
		s.enqueueLocked(s.newEvent("lever_app_first_active", eventData{}, now))
	}
	if emitActiveDay {
		s.enqueueLocked(s.newEvent("lever_app_active_day", eventData{}, now))
	}
	if emitFeatureActive {
		s.enqueueLocked(s.newEvent("lever_feature_active", eventData{Feature: feature}, now))
	}
	data.Feature = feature
	s.enqueueLocked(s.newEvent("lever_feature_used", data, now))
	return true
}

func (s *Service) recordActivationLocked(feature Feature, now time.Time) {
	day := now.Format("2006-01-02")
	next := s.state
	changed := false
	emitActivated := false
	emitCoreDay := false

	if !slices.Contains(next.ActivatedFeatures, feature) {
		next.ActivatedFeatures = append(slices.Clone(next.ActivatedFeatures), feature)
		changed = true
		emitActivated = true
	}
	if next.CoreDay != day {
		next.CoreDay = day
		next.CoreFeatures = nil
		changed = true
	}
	if !slices.Contains(next.CoreFeatures, feature) {
		next.CoreFeatures = append(slices.Clone(next.CoreFeatures), feature)
		changed = true
		emitCoreDay = true
	}
	if changed && !s.persistLocked(next) {
		return
	}
	if emitActivated {
		s.enqueueLocked(s.newEvent("lever_app_activated", eventData{Feature: feature}, now))
	}
	if emitCoreDay {
		s.enqueueLocked(s.newEvent("lever_core_active_day", eventData{Feature: feature}, now))
	}
}

func (s *Service) persistLocked(next state) bool {
	if err := saveState(s.path, next); err != nil {
		slog.Warn("analytics_state_save_failed", "error", err)
		return false
	}
	s.state = next
	return true
}

func (s *Service) newEvent(name string, data eventData, now time.Time) event {
	data.Product = productName
	data.Source = sourceApp
	data.SchemaVersion = schemaVersion
	data.Lib = libName
	data.LibVersion = s.version
	data.ProcessPersonProfile = false
	data.AppVersion = s.version
	data.OS = runtimeOS
	data.Arch = runtimeArch
	data.CohortDate = s.state.FirstActive
	data.FirstSeenDate = s.state.FirstSeen
	data.CohortOrigin = s.state.CohortOrigin
	data.FirstAppVersion = s.state.FirstVersion
	return event{
		APIKey:     s.token,
		Event:      name,
		DistinctID: s.state.ID,
		UUID:       uuid.NewString(),
		Timestamp:  now,
		Properties: data,
	}
}

func (s *Service) enqueueLocked(e event) {
	select {
	case s.queue <- queuedEvent{event: e, generation: s.generation}:
	default:
		slog.Warn("analytics_queue_full", "event", e.Event)
	}
}

func (s *Service) drainLocked() {
	for {
		select {
		case <-s.queue:
		default:
			return
		}
	}
}

func (s *Service) work() {
	defer close(s.done)
	defer func() {
		if recovered := recover(); recovered != nil {
			s.mu.Lock()
			s.available = false
			s.cancelSends()
			s.mu.Unlock()
			slog.Error("analytics_worker_panicked", "panic", recovered)
		}
	}()
	for {
		select {
		case <-s.stop.Done():
			return
		case item := <-s.queue:
			s.send(item)
		}
	}
}
