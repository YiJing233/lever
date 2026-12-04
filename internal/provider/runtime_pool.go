package provider

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"lever/internal/device"
	"lever/internal/workspace"
)

const (
	defaultRuntimeIdleTimeout = 20 * time.Minute
	defaultRuntimeMaxIdle     = 6
)

type runtimePoolKey struct {
	stateDir  string
	sessionID string
}

type poolEntry interface {
	comparable
	alive() bool
	matches(EvictFilter) bool
	parkedTime() time.Time
	setParkedTime(time.Time)
	startIdle(onExpire func(), timeout time.Duration)
	stopIdle() bool
	close()
}

type residentPool[T poolEntry] struct {
	maxEnv     string
	timeoutEnv string

	mu      sync.Mutex
	entries map[runtimePoolKey]T
}

func newResidentPool[T poolEntry](maxEnv, timeoutEnv string) *residentPool[T] {
	return &residentPool[T]{
		maxEnv:     maxEnv,
		timeoutEnv: timeoutEnv,
		entries:    map[runtimePoolKey]T{},
	}
}

func (p *residentPool[T]) maxIdle() int {
	if raw := os.Getenv(p.maxEnv); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n >= 0 {
			return n
		}
	}
	return defaultRuntimeMaxIdle
}

func (p *residentPool[T]) idleTimeout() time.Duration {
	if raw := os.Getenv(p.timeoutEnv); raw != "" {
		if d, err := time.ParseDuration(raw); err == nil && d > 0 {
			return d
		}
	}
	return defaultRuntimeIdleTimeout
}

func (p *residentPool[T]) take(stateDir, sessionID string) (T, bool) {
	var zero T
	if stateDir == "" || sessionID == "" {
		return zero, false
	}
	key := runtimePoolKey{stateDir: stateDir, sessionID: sessionID}
	p.mu.Lock()
	r, ok := p.entries[key]
	delete(p.entries, key)
	p.mu.Unlock()
	return r, ok
}

func (p *residentPool[T]) park(stateDir, sessionID string, r T) {
	maxIdle := p.maxIdle()
	if stateDir == "" || sessionID == "" || maxIdle == 0 || !r.alive() {
		r.close()
		return
	}
	timeout := p.idleTimeout()
	key := runtimePoolKey{stateDir: stateDir, sessionID: sessionID}
	var evicted []T
	p.mu.Lock()
	if prev, ok := p.entries[key]; ok && prev != r {
		delete(p.entries, key)
		evicted = append(evicted, prev)
	}
	for {
		count := 0
		var oldestKey runtimePoolKey
		var oldest T
		var hasOldest bool
		for k, candidate := range p.entries {
			if k.stateDir != stateDir {
				continue
			}
			count++
			if !hasOldest || candidate.parkedTime().Before(oldest.parkedTime()) {
				oldestKey, oldest, hasOldest = k, candidate, true
			}
		}
		if count < maxIdle || !hasOldest {
			break
		}
		delete(p.entries, oldestKey)
		evicted = append(evicted, oldest)
	}
	r.setParkedTime(time.Now())
	r.startIdle(func() {
		p.removeIf(key, r)
	}, timeout)
	p.entries[key] = r
	p.mu.Unlock()
	for _, old := range evicted {
		old.close()
	}
}

func (p *residentPool[T]) removeIf(key runtimePoolKey, r T) {
	p.mu.Lock()
	if cur, ok := p.entries[key]; ok && cur == r {
		delete(p.entries, key)
	}
	p.mu.Unlock()
}

func (p *residentPool[T]) has(stateDir, sessionID string) bool {
	if stateDir == "" || sessionID == "" {
		return false
	}
	p.mu.Lock()
	r, ok := p.entries[runtimePoolKey{stateDir: stateDir, sessionID: sessionID}]
	p.mu.Unlock()
	return ok && r.alive()
}

func (p *residentPool[T]) evict(stateDir string, filter EvictFilter) int {
	if filter.empty() {
		return 0
	}
	var victims []T
	p.mu.Lock()
	for key, r := range p.entries {
		if key.stateDir != stateDir {
			continue
		}
		if filter.SessionID != "" && key.sessionID != filter.SessionID {
			continue
		}
		if !r.matches(filter) {
			continue
		}
		delete(p.entries, key)
		victims = append(victims, r)
	}
	p.mu.Unlock()
	for _, v := range victims {
		v.close()
	}
	return len(victims)
}

func matchesEvictScope(filter EvictFilter, providerID, cwd string, dirs []string) bool {
	if filter.ProviderID != "" && providerID != filter.ProviderID {
		return false
	}
	if filter.PathPrefix != "" {
		matched := workspace.Contains(filter.PathPrefix, cwd) ||
			slices.ContainsFunc(dirs, func(dir string) bool { return workspace.Contains(filter.PathPrefix, dir) })
		if !matched {
			return false
		}
	}
	return true
}

func hashFingerprint(payload any) string {
	raw, _ := json.Marshal(payload)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// watchTurnCancel binds a single turn's cancellation context to a potentially
// reused resident process without tying the process's lifetime to ctx.
func watchTurnCancel(ctx context.Context, p *device.Process, interrupt func()) (stop func(), triggered *atomic.Bool) {
	watchStop := make(chan struct{})
	watchDone := make(chan struct{})
	triggered = &atomic.Bool{}
	var once sync.Once
	go func() {
		defer close(watchDone)
		select {
		case <-watchStop:
			return
		case <-p.Done:
			return
		case <-ctx.Done():
			select {
			case <-watchStop:
				return
			default:
			}
			triggered.Store(true)
			if interrupt != nil {
				go interrupt()
			}
		}
		select {
		case <-watchStop:
		case <-p.Done:
		case <-time.After(4 * time.Second):
			p.Terminate()
		}
	}()
	return func() {
		once.Do(func() { close(watchStop) })
		<-watchDone
	}, triggered
}

var (
	defaultCodexPool = newResidentPool[*codexResident]("LEVER_CODEX_MAX_IDLE", "LEVER_CODEX_IDLE_TIMEOUT")
	defaultACPPool   = newResidentPool[*acpResident]("LEVER_ACP_MAX_IDLE", "LEVER_ACP_IDLE_TIMEOUT")
)

// CloseRuntimeSessions closes all idle resident provider processes (Claude,
// Codex, and ACP/Antigravity) owned by stateDir.
func CloseRuntimeSessions(stateDir string) {
	CloseClaudeSessions(stateDir)
	defaultCodexPool.evict(stateDir, EvictFilter{All: true})
	defaultACPPool.evict(stateDir, EvictFilter{All: true})
}

// EvictRuntimeSessions closes idle resident provider processes matching filter.
func EvictRuntimeSessions(stateDir string, filter EvictFilter) int {
	return EvictClaudeSessions(stateDir, filter) +
		defaultCodexPool.evict(stateDir, filter) +
		defaultACPPool.evict(stateDir, filter)
}

// HasResidentCodex reports whether an idle resident Codex app-server is parked
// for (stateDir, sessionID).
func HasResidentCodex(stateDir, sessionID string) bool {
	return defaultCodexPool.has(stateDir, sessionID)
}

// HasResidentACP reports whether an idle resident ACP/Antigravity runtime is
// parked for (stateDir, sessionID).
func HasResidentACP(stateDir, sessionID string) bool {
	return defaultACPPool.has(stateDir, sessionID)
}

// --- Codex resident ---

type codexResident struct {
	p              *device.Process
	providerID     string
	cwd            string
	roots          []string
	threadID       string
	fingerprint    string
	mcpRelay       *claudeMCPRelay
	cliRelay       *agentCLIRelay
	cleanupSandbox func()
	reqSeq         atomic.Int64
	parkedAt       time.Time

	idleStop     chan struct{}
	idleDone     chan struct{}
	idleStopOnce sync.Once
	idleClean    bool
	closeOnce    sync.Once
}

func (r *codexResident) alive() bool {
	if r == nil || r.p == nil {
		return false
	}
	select {
	case <-r.p.Done:
		return false
	default:
		return true
	}
}

func (r *codexResident) matches(filter EvictFilter) bool {
	return matchesEvictScope(filter, r.providerID, r.cwd, r.roots)
}

func (r *codexResident) parkedTime() time.Time     { return r.parkedAt }
func (r *codexResident) setParkedTime(t time.Time) { r.parkedAt = t }

func codexIdleFrameBenign(raw []byte) bool {
	f, err := decode(raw)
	if err != nil {
		return false
	}
	// Any server-initiated request (non-nil id) cannot be answered while idle.
	if f["id"] != nil {
		return false
	}
	switch str(f["method"]) {
	case "account/rateLimits/updated",
		"thread/tokenUsage/updated",
		"thread/status/changed",
		"thread/name/updated",
		"app/list/updated",
		"mcpServer/oauthLogin/completed":
		return true
	default:
		return false
	}
}

func (r *codexResident) startIdle(onExpire func(), timeout time.Duration) {
	r.idleStop = make(chan struct{})
	r.idleDone = make(chan struct{})
	r.idleStopOnce = sync.Once{}
	r.idleClean = false
	stop, done := r.idleStop, r.idleDone
	go func() {
		defer close(done)
		timer := time.NewTimer(timeout)
		defer timer.Stop()
		for {
			select {
			case <-stop:
				r.idleClean = r.alive()
				return
			case <-r.p.Done:
				onExpire()
				r.closeProcess()
				return
			case <-timer.C:
				onExpire()
				r.closeProcess()
				return
			case frame, ok := <-r.p.Frames:
				if !ok || !codexIdleFrameBenign(frame) {
					onExpire()
					r.closeProcess()
					return
				}
			}
		}
	}()
}

func (r *codexResident) stopIdle() bool {
	if r == nil {
		return false
	}
	if r.idleDone == nil {
		return r.alive()
	}
	r.idleStopOnce.Do(func() { close(r.idleStop) })
	<-r.idleDone
	clean := r.idleClean && r.alive()
	r.idleStop, r.idleDone, r.idleClean = nil, nil, false
	return clean
}

func (r *codexResident) close() {
	if r == nil {
		return
	}
	r.stopIdle()
	r.closeProcess()
}

func (r *codexResident) closeProcess() {
	r.closeOnce.Do(func() {
		if r.p != nil {
			r.p.Close()
		}
		if r.mcpRelay != nil {
			r.mcpRelay.close()
		}
		if r.cliRelay != nil {
			r.cliRelay.close()
		}
		if r.cleanupSandbox != nil {
			r.cleanupSandbox()
		}
	})
}

func codexLaunchFingerprint(in Input, executablePath, cwd string, roots []string) string {
	disabled := slices.Clone(in.Skills.Disabled)
	slices.Sort(disabled)
	sortedRoots := slices.Clone(roots)
	slices.Sort(sortedRoots)
	return hashFingerprint(struct {
		Executable     string
		ProviderID     string
		ProviderArgs   []string
		ProviderEnv    map[string]string
		ConfigDir      string
		ShadowHome     string
		ManagedProfile bool
		CWD            string
		Roots          []string
		Permission     string
		SkillArgs      []string
		SkillAssets    string
		SkillRoots     []string
		SkillBundled   []string
		SkillDisabled  []string
		HasMCP         bool
		AgentSandbox   bool
	}{
		Executable:     executablePath,
		ProviderID:     in.Provider.ID,
		ProviderArgs:   in.Provider.Args,
		ProviderEnv:    in.Provider.Env,
		ConfigDir:      ConfigurationDirectory(in.Provider),
		ShadowHome:     in.Provider.ShadowHome,
		ManagedProfile: in.Provider.ManagedProfile,
		CWD:            cwd,
		Roots:          sortedRoots,
		Permission:     in.Selection.Permission,
		SkillArgs:      codexSkillArguments(in.Skills),
		SkillAssets:    in.Skills.Assets,
		SkillRoots:     in.Skills.Roots,
		SkillBundled:   in.Skills.Bundled,
		SkillDisabled:  disabled,
		HasMCP:         in.MCPURL != "",
		AgentSandbox:   in.AgentSandbox,
	})
}

// --- ACP / Antigravity resident ---

type acpResident struct {
	c                  *acpRuntime
	state              acpState
	providerID         string
	cwd                string
	dirs               []string
	nativeID           string
	systemPromptAppend string
	fingerprint        string
	mcpRelay           *claudeMCPRelay
	cliRelay           *agentCLIRelay
	parkedAt           time.Time

	idleStop     chan struct{}
	idleDone     chan struct{}
	idleStopOnce sync.Once
	idleClean    bool
	closeOnce    sync.Once
}

func (r *acpResident) alive() bool {
	if r == nil || r.c == nil || r.c.process == nil || r.c.conn == nil {
		return false
	}
	select {
	case <-r.c.process.Done:
		return false
	case <-r.c.conn.Done():
		return false
	case <-r.c.ctx.Done():
		return false
	default:
		return true
	}
}

func (r *acpResident) matches(filter EvictFilter) bool {
	return matchesEvictScope(filter, r.providerID, r.cwd, r.dirs)
}

func (r *acpResident) parkedTime() time.Time     { return r.parkedAt }
func (r *acpResident) setParkedTime(t time.Time) { r.parkedAt = t }

func (r *acpResident) startIdle(onExpire func(), timeout time.Duration) {
	r.idleStop = make(chan struct{})
	r.idleDone = make(chan struct{})
	r.idleStopOnce = sync.Once{}
	r.idleClean = false
	stop, done := r.idleStop, r.idleDone
	go func() {
		defer close(done)
		timer := time.NewTimer(timeout)
		defer timer.Stop()
		select {
		case <-stop:
			r.idleClean = r.alive()
			return
		case <-r.c.process.Done:
		case <-r.c.conn.Done():
		case <-r.c.ctx.Done():
		case <-timer.C:
		}
		onExpire()
		r.closeProcess()
	}()
}

func (r *acpResident) stopIdle() bool {
	if r == nil {
		return false
	}
	if r.idleDone == nil {
		return r.alive()
	}
	r.idleStopOnce.Do(func() { close(r.idleStop) })
	<-r.idleDone
	clean := r.idleClean && r.alive()
	r.idleStop, r.idleDone, r.idleClean = nil, nil, false
	return clean
}

func (r *acpResident) close() {
	if r == nil {
		return
	}
	r.stopIdle()
	r.closeProcess()
}

func (r *acpResident) closeProcess() {
	r.closeOnce.Do(func() {
		if r.c != nil {
			r.c.close()
		}
		if r.mcpRelay != nil {
			r.mcpRelay.close()
		}
		if r.cliRelay != nil {
			r.cliRelay.close()
		}
	})
}

func acpLaunchFingerprint(in Input, executablePath, cwd string, directories []string, hasSystemPromptAppend bool) string {
	nativeSkills := slices.Clone(in.Skills.NativeSkills)
	slices.Sort(nativeSkills)
	disabled := slices.Clone(in.Skills.Disabled)
	slices.Sort(disabled)
	instructions := ""
	if hasSystemPromptAppend {
		instructions = in.Profile.Instructions
	}
	return hashFingerprint(struct {
		Executable        string
		ProviderID        string
		ProviderType      string
		Command           string
		ProviderArgs      []string
		ProviderEnv       map[string]string
		AuthMethod        string
		GCPProject        string
		GCPLocation       string
		CWD               string
		Directories       []string
		Permission        string
		Instructions      string
		NativeSkills      []string
		DisabledSkills    []string
		AntigravitySkills map[string]string
		HasMCP            bool
		AgentSandbox      bool
	}{
		Executable:        executablePath,
		ProviderID:        in.Provider.ID,
		ProviderType:      in.Provider.Type,
		Command:           in.Provider.Command,
		ProviderArgs:      in.Provider.Args,
		ProviderEnv:       in.Provider.Env,
		AuthMethod:        in.Provider.AuthMethod,
		GCPProject:        in.Provider.GCPProject,
		GCPLocation:       in.Provider.GCPLocation,
		CWD:               cwd,
		Directories:       directories,
		Permission:        in.Selection.Permission,
		Instructions:      instructions,
		NativeSkills:      nativeSkills,
		DisabledSkills:    disabled,
		AntigravitySkills: in.Skills.AntigravitySkills,
		HasMCP:            in.MCPURL != "",
		AgentSandbox:      in.AgentSandbox,
	})
}
