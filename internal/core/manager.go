package core

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/StrStark/advance-download-manager/internal/nettransport"
)

const DefaultUserAgent = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0 Safari/537.36"

// Event names emitted to the frontend.
const (
	EventProgress     = "progress"             // []Progress, a few times per second
	EventJob          = "job"                  // Job, on any state change
	EventRemoved      = "jobs:removed"         // []string
	EventDeleteExport = "native:delete-export" // []string
	EventBatch        = "batch"                // Batch
	EventBatchDel     = "batch:removed"
	EventDone         = "job:done" // Job, completed
	EventSettings     = "settings"
)

// State is a full snapshot for initial UI load.
type State struct {
	Jobs     []Job    `json:"jobs"`
	Batches  []Batch  `json:"batches"`
	Settings Settings `json:"settings"`
}

// AddRequest describes a single new download.
type AddRequest struct {
	URL              string            `json:"url"`
	Filename         string            `json:"filename"`
	Dir              string            `json:"dir"`
	Connections      int               `json:"connections"`
	Headers          map[string]string `json:"headers"`
	Paused           bool              `json:"paused"`
	AllowHTTP        bool              `json:"allowHttp"`
	DestinationProof string            `json:"destinationProof,omitempty"`
	// Hints from a previous probe so the list looks right immediately.
	Size int64 `json:"size"`
}

// BatchRequest creates a batch plus its items.
type BatchRequest struct {
	Name        string       `json:"name"`
	Dir         string       `json:"dir"`
	MaxParallel int          `json:"maxParallel"`
	Sequential  bool         `json:"sequential"`
	Connections int          `json:"connections"`
	Paused      bool         `json:"paused"`
	Items       []AddRequest `json:"items"`
}

type speedState struct {
	last  int64
	at    time.Time
	speed float64
}

func (s *speedState) update(t time.Time, transferred int64, active bool) float64 {
	elapsed := t.Sub(s.at).Seconds()
	delta := transferred - s.last
	if !active || s.at.IsZero() || delta <= 0 {
		s.speed = 0
	} else if elapsed > 0 {
		rate := float64(delta) / elapsed
		if s.speed == 0 {
			s.speed = rate
		} else {
			s.speed = 0.35*rate + 0.65*s.speed
		}
	} else {
		return s.speed
	}
	s.last, s.at = transferred, t
	return s.speed
}

// Manager owns all jobs and schedules runners.
type Manager struct {
	transfers transferCounters

	mu       sync.Mutex
	jobs     map[string]*Job
	order    []string
	batches  map[string]*Batch
	settings Settings
	runners  map[string]*runner
	dirty    bool
	closing  bool

	client          *http.Client
	router          Router
	privateRoot     string
	persistMu       sync.Mutex
	limiter         *Limiter
	store           *Store
	emit            Emitter
	wake            chan struct{}
	connMu          sync.Mutex
	connTotal       int
	readTestRunning bool // guarded by mu
	connHosts       map[string]int
	connNetworks    map[string]int
	connSharedUntil map[string]time.Time
	connWake        chan struct{}
	diagnostics     atomic.Bool

	comparisonCooldowns map[string]time.Time // guarded by mu
	cancelComparison    context.CancelFunc   // guarded by mu
	comparisonProgress  *ComparisonProgress  // guarded by mu
}

// SetDiagnostics controls instrumentation for new requests in this process.
func (m *Manager) SetDiagnostics(enabled bool) { m.diagnostics.Store(enabled) }

func DefaultSettings() Settings {
	dir := os.Getenv("ADM_DOWNLOAD_DIR")
	if dir == "" {
		home, _ := os.UserHomeDir()
		dir = filepath.Join(home, "Downloads")
	}
	settings := Settings{
		DownloadDir:           dir,
		MaxActive:             3,
		DefaultConnections:    16,
		MaxRetries:            6,
		PerHostLimit:          32,
		GlobalConnectionLimit: 32,
		Theme:                 "system",
		CategorizeByType:      false,
	}
	if runtime.GOOS == "android" {
		settings.MultiLink = true
		settings.Links = []string{"kind:wifi", "kind:cellular"}
		settings.CellularConsent = true
	}
	return settings
}

func NewManager(store *Store, emit Emitter) *Manager {
	if emit == nil {
		emit = nopEmitter{}
	}
	transport := nettransport.NewDirect(nil)
	return &Manager{
		jobs:            map[string]*Job{},
		batches:         map[string]*Batch{},
		runners:         map[string]*runner{},
		settings:        DefaultSettings(),
		client:          &http.Client{Transport: transport, CheckRedirect: SafeRedirect},
		limiter:         NewLimiter(0),
		store:           store,
		emit:            emit,
		wake:            make(chan struct{}, 1),
		connHosts:       map[string]int{},
		connNetworks:    map[string]int{},
		connSharedUntil: map[string]time.Time{},
		connWake:        make(chan struct{}),
	}
}

func (s Settings) independentNetworkBudgets() bool {
	return s.MultiLink && s.CellularConsent &&
		s.GlobalConnectionLimit >= dualNetworkWorkers && s.PerHostLimit >= dualNetworkWorkers &&
		slices.Contains(s.Links, "kind:wifi") && slices.Contains(s.Links, "kind:cellular")
}

func (m *Manager) acquireConnection(ctx context.Context, host, network string) bool {
	for {
		if ctx.Err() != nil {
			return false
		}
		m.connMu.Lock()
		if m.reserveConnectionLocked(host, network, m.settingsCopy()) {
			m.connMu.Unlock()
			return true
		}
		wake := m.connWake
		m.connMu.Unlock()
		select {
		case <-ctx.Done():
			return false
		case <-wake:
		}
	}
}

func (m *Manager) tryConnection(host, network string) bool {
	m.connMu.Lock()
	defer m.connMu.Unlock()
	return m.reserveConnectionLocked(host, network, m.settingsCopy())
}

func (m *Manager) reserveConnectionLocked(host, network string, settings Settings) bool {
	if (settings.GlobalConnectionLimit > 0 && m.connTotal >= settings.GlobalConnectionLimit) ||
		(settings.PerHostLimit > 0 && m.connHosts[host] >= settings.PerHostLimit) {
		return false
	}
	if settings.independentNetworkBudgets() {
		if (network == "wifi" || network == "cellular") && m.connNetworks[network] >= maxJobWorkers {
			return false
		}
		if m.connHosts[host] >= maxJobWorkers && time.Now().Before(m.connSharedUntil[host]) {
			return false
		}
	}
	m.connTotal++
	m.connHosts[host]++
	m.connNetworks[network]++
	return true
}

// A server that explicitly throttles requests gets the original shared cap.
// Active requests keep their leases and drain naturally.
func (m *Manager) noteServerThrottle(host string, err error) {
	var response *httpError
	if !errors.As(err, &response) || (response.code != http.StatusTooManyRequests &&
		(response.code != http.StatusServiceUnavailable || response.retryAfter == "")) {
		return
	}
	m.connMu.Lock()
	defer m.connMu.Unlock()
	if !m.settingsCopy().independentNetworkBudgets() {
		return
	}
	now := time.Now()
	for key, until := range m.connSharedUntil {
		if !now.Before(until) {
			delete(m.connSharedUntil, key)
		}
	}
	delay := time.Minute
	retryAfter := strings.TrimSpace(response.retryAfter)
	if seconds, err := time.ParseDuration(retryAfter + "s"); err == nil {
		delay = max(delay, seconds)
	} else if when, err := http.ParseTime(retryAfter); err == nil {
		delay = max(delay, when.Sub(now))
	}
	delay = min(delay, 5*time.Minute)
	if until := now.Add(delay); until.After(m.connSharedUntil[host]) {
		m.connSharedUntil[host] = until
	}
}

func (m *Manager) releaseConnection(host, network string) {
	m.connMu.Lock()
	if m.connTotal > 0 {
		m.connTotal--
	}
	if n := m.connHosts[host]; n <= 1 {
		delete(m.connHosts, host)
	} else {
		m.connHosts[host] = n - 1
	}
	if n := m.connNetworks[network]; n <= 1 {
		delete(m.connNetworks, network)
	} else {
		m.connNetworks[network] = n - 1
	}
	m.wakeConnectionsLocked()
	m.connMu.Unlock()
}

func (m *Manager) wakeConnectionsLocked() {
	close(m.connWake)
	m.connWake = make(chan struct{})
}

// ProbeOnRoute accounts for a user-initiated preview alongside downloads.
func (m *Manager) ProbeOnRoute(ctx context.Context, route Route, rawURL string, headers map[string]string) (ProbeResult, error) {
	host := jobHost(rawURL)
	if !m.acquireConnection(ctx, host, route.Kind) {
		return ProbeResult{}, ctx.Err()
	}
	defer m.releaseConnection(host, route.Kind)
	return Probe(ctx, route.Client, rawURL, headers)
}

// SetEmitter swaps the event sink.
func (m *Manager) SetEmitter(e Emitter) {
	m.mu.Lock()
	m.emit = e
	m.mu.Unlock()
}

// Start loads persisted state and runs the background loops until ctx ends.
func (m *Manager) Start(ctx context.Context) error {
	if m.store != nil {
		st, err := m.store.Load()
		if err != nil {
			return err
		}
		m.mu.Lock()
		if st.Settings.MaxActive > 0 {
			m.settings = st.Settings
		}
		for i := range st.Jobs {
			j := st.Jobs[i]
			if j.Status.IsActive() {
				j.Status = StatusQueued // interrupted by shutdown: pick it back up
			}
			m.jobs[j.ID] = &j
			m.order = append(m.order, j.ID)
		}
		for i := range st.Batches {
			b := st.Batches[i]
			m.batches[b.ID] = &b
		}
		m.sortLocked()
		m.limiter.SetRate(m.settings.SpeedLimit)
		m.mu.Unlock()
	}
	go m.loop(ctx)
	m.kick()
	return nil
}

// Shutdown stops all runners and persists state.
func (m *Manager) Shutdown() {
	m.mu.Lock()
	m.closing = true
	rs := make([]*runner, 0, len(m.runners))
	for id, r := range m.runners {
		if j := m.jobs[id]; j != nil {
			rs = append(rs, r)
			j.Status = StatusQueued // resume on next launch
		}
	}
	m.mu.Unlock()
	for _, r := range rs {
		r.cancel()
	}
	for _, r := range rs {
		select {
		case <-r.done:
		case <-time.After(3 * time.Second):
		}
	}
	m.persist()
	if transport, ok := m.client.Transport.(*http.Transport); ok {
		transport.CloseIdleConnections()
	}
}

func (m *Manager) loop(ctx context.Context) {
	progress := time.NewTicker(400 * time.Millisecond)
	save := time.NewTicker(time.Second)
	defer progress.Stop()
	defer save.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-m.wake:
			m.schedule()
		case <-progress.C:
			m.tickProgress()
		case <-save.C:
			m.mu.Lock()
			for id, r := range m.runners {
				m.syncRunnerLocked(id, r)
			}
			dirty := m.dirty || len(m.runners) > 0
			m.dirty = false
			m.mu.Unlock()
			if dirty {
				m.persist()
			}
		}
	}
}

func (m *Manager) kick() {
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

func (m *Manager) persist() {
	if m.store == nil {
		return
	}
	m.persistMu.Lock()
	defer m.persistMu.Unlock()
	st := m.Snapshot()
	_ = m.store.Save(st)
}

// ---------- queries ----------

func (m *Manager) Snapshot() State {
	m.mu.Lock()
	defer m.mu.Unlock()
	st := State{Settings: m.settings, Jobs: make([]Job, 0, len(m.order)), Batches: make([]Batch, 0, len(m.batches))}
	for _, id := range m.order {
		st.Jobs = append(st.Jobs, m.jobViewLocked(id))
	}
	for _, b := range m.batches {
		st.Batches = append(st.Batches, *b)
	}
	slices.SortFunc(st.Batches, func(a, b Batch) int { return int(a.CreatedAt - b.CreatedAt) })
	return st
}

func (m *Manager) jobViewLocked(id string) Job {
	j := *m.jobs[id]
	if r := m.runners[id]; r != nil {
		j.Segments = r.segments()
		j.Downloaded = r.downloaded.Load()
	} else {
		j.Segments = slices.Clone(j.Segments)
	}
	return j
}

func (m *Manager) jobCopy(id string) *Job {
	m.mu.Lock()
	defer m.mu.Unlock()
	j, ok := m.jobs[id]
	if !ok {
		return nil
	}
	c := *j
	c.Segments = slices.Clone(j.Segments)
	return &c
}

func (m *Manager) settingsCopy() Settings {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.settings
}

func (m *Manager) Settings() Settings { return m.settingsCopy() }

// Job returns a snapshot of one job.
func (m *Manager) Job(id string) (Job, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.jobs[id]; !ok {
		return Job{}, false
	}
	return m.jobViewLocked(id), true
}

// ActiveCount is the number of jobs currently probing or downloading.
func (m *Manager) ActiveCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	count := 0
	for id := range m.runners {
		if m.jobs[id] != nil {
			count++
		}
	}
	return count
}

// HasQueued reports whether the foreground service should bridge a handoff.
func (m *Manager) HasQueued() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, job := range m.jobs {
		if job.Status == StatusQueued {
			return true
		}
	}
	return false
}

// Client exposes the shared HTTP client (used for probing from the UI).
func (m *Manager) Client() *http.Client { return m.client }

// ---------- commands ----------

func (m *Manager) Add(req AddRequest) (Job, error) {
	m.mu.Lock()
	j, err := m.newJobLocked(req, "")
	if err != nil {
		m.mu.Unlock()
		return Job{}, err
	}
	m.dirty = true
	view := *j
	m.mu.Unlock()
	m.emit.Emit(EventJob, view)
	m.kick()
	return view, nil
}

func (m *Manager) AddBatch(req BatchRequest) (Batch, error) {
	if len(req.Items) == 0 {
		return Batch{}, errors.New("batch has no items")
	}
	m.mu.Lock()
	b := &Batch{
		ID:          newID(),
		Name:        strings.TrimSpace(req.Name),
		Dir:         req.Dir,
		MaxParallel: req.MaxParallel,
		Sequential:  req.Sequential,
		CreatedAt:   now(),
	}
	if b.Name == "" {
		b.Name = "Batch " + time.Now().Format("Jan 2 15:04")
	}
	if b.Dir == "" {
		b.Dir = m.settings.DownloadDir
	}
	if b.MaxParallel <= 0 {
		b.MaxParallel = m.settings.MaxActive
	}
	m.batches[b.ID] = b
	var views []Job
	for _, it := range req.Items {
		if it.Dir == "" {
			it.Dir = b.Dir
		}
		if it.Connections == 0 {
			it.Connections = req.Connections
		}
		it.Paused = it.Paused || req.Paused
		j, err := m.newJobLocked(it, b.ID)
		if err != nil {
			continue // skip invalid entries rather than failing the whole batch
		}
		views = append(views, *j)
	}
	if len(views) == 0 {
		delete(m.batches, b.ID)
		m.mu.Unlock()
		return Batch{}, errors.New("no valid URLs in batch")
	}
	m.dirty = true
	bv := *b
	m.mu.Unlock()
	m.emit.Emit(EventBatch, bv)
	for _, v := range views {
		m.emit.Emit(EventJob, v)
	}
	m.kick()
	return bv, nil
}

func (m *Manager) newJobLocked(req AddRequest, batchID string) (*Job, error) {
	u := directLink(strings.TrimSpace(req.URL))
	if err := validateDownloadURL(u, req.Headers, req.AllowHTTP || m.privateRoot == ""); err != nil {
		return nil, err
	}
	dir := req.Dir
	if dir == "" {
		dir = m.settings.DownloadDir
	}
	conns := req.Connections
	if conns <= 0 {
		conns = m.settings.DefaultConnections
	}
	conns = min(conns, 32)
	name := SanitizeFilename(req.Filename)
	if strings.TrimSpace(req.Filename) == "" {
		name = ""
	}
	size := req.Size
	if size == 0 {
		size = -1
	}
	j := &Job{
		ID:               newID(),
		BatchID:          batchID,
		URL:              u,
		Filename:         name,
		Dir:              expandHome(dir),
		Category:         CategoryFor(name),
		Size:             size,
		Status:           StatusQueued,
		Connections:      conns,
		Headers:          req.Headers,
		AllowHTTP:        req.AllowHTTP,
		DestinationProof: req.DestinationProof,
		Position:         m.nextPositionLocked(),
		CreatedAt:        now(),
	}
	if name == "" {
		j.Filename = FilenameFromURLString(u)
		j.Category = CategoryFor(j.Filename)
	}
	// Serialize the final check with insertion, including simultaneous RPCs.
	if req.DestinationProof != "" {
		for _, existing := range m.jobs {
			if existing.Status != StatusCompleted && strings.EqualFold(existing.Filename, j.Filename) {
				return nil, errors.New("another download already uses this name; choose a new filename")
			}
		}
	}
	if m.settings.CategorizeByType && req.Dir == "" && batchID == "" && j.Category != "other" {
		j.Dir = filepath.Join(j.Dir, strings.ToUpper(j.Category[:1])+j.Category[1:])
	}
	if m.privateRoot != "" {
		j.Dir = filepath.Join(m.privateRoot, j.ID)
	}
	if req.Paused {
		j.Status = StatusPaused
	}
	m.jobs[j.ID] = j
	m.order = append(m.order, j.ID)
	return j, nil
}

// SetPrivateDownloadRoot configures Android staging before the manager starts.
func (m *Manager) SetPrivateDownloadRoot(dir string) { m.privateRoot = dir }

func (m *Manager) nextPositionLocked() int {
	p := 0
	for _, j := range m.jobs {
		p = max(p, j.Position+1)
	}
	return p
}

// Pause stops the given jobs, keeping their progress.
func (m *Manager) Pause(ids []string) {
	m.mu.Lock()
	var stop []*runner
	var views []Job
	for _, id := range ids {
		j, ok := m.jobs[id]
		if !ok || j.Status == StatusCompleted || j.Status == StatusPaused {
			continue
		}
		if r := m.runners[id]; r != nil {
			stop = append(stop, r)
		}
		j.Status = StatusPaused
		views = append(views, m.jobViewLocked(id))
	}
	m.dirty = true
	m.mu.Unlock()
	for _, r := range stop {
		r.cancel()
	}
	for _, v := range views {
		m.emit.Emit(EventJob, v)
	}
}

// Resume re-queues paused or failed jobs.
func (m *Manager) Resume(ids []string) {
	m.ResumeConfirmed(ids, false)
}

// ResumeConfirmed allows the UI to explicitly authorize a legacy HTTP job.
func (m *Manager) ResumeConfirmed(ids []string, allowHTTP bool) {
	m.mu.Lock()
	var views []Job
	for _, id := range ids {
		j, ok := m.jobs[id]
		if !ok || (j.Status != StatusPaused && j.Status != StatusFailed) {
			continue
		}
		if allowHTTP && (strings.HasPrefix(strings.ToLower(j.URL), "http://") || strings.HasPrefix(strings.ToLower(j.URL), "ftp://")) && validateDownloadURL(j.URL, j.Headers, true) == nil {
			j.AllowHTTP = true
		}
		// A runner that is still winding down will see Queued and leave it.
		j.Status = StatusQueued
		j.Error = ""
		views = append(views, *j)
	}
	m.dirty = true
	m.mu.Unlock()
	for _, v := range views {
		m.emit.Emit(EventJob, v)
	}
	m.kick()
}

// Remove deletes jobs from the list, optionally deleting files on disk.
func (m *Manager) Remove(ids []string, deleteFiles bool) {
	m.mu.Lock()
	var stop []*runner
	type stagedRemoval struct {
		job     Job
		runner  *runner
		partial bool
	}
	var files []stagedRemoval
	var exports []string
	removed := map[string]bool{}
	for _, id := range ids {
		j, ok := m.jobs[id]
		if !ok {
			continue
		}
		r := m.runners[id]
		if r != nil {
			stop = append(stop, r)
		}
		if j.Status != StatusCompleted {
			files = append(files, stagedRemoval{job: *j, runner: r, partial: true})
		} else if deleteFiles {
			files = append(files, stagedRemoval{job: *j})
			exports = append(exports, id)
		}
		delete(m.jobs, id)
		removed[id] = true
	}
	m.order = slices.DeleteFunc(m.order, func(id string) bool { return removed[id] })
	// Drop batches that became empty.
	var emptyBatches []string
	for bid := range m.batches {
		if !m.batchHasJobsLocked(bid) {
			delete(m.batches, bid)
			emptyBatches = append(emptyBatches, bid)
		}
	}
	m.dirty = true
	m.mu.Unlock()
	for _, r := range stop {
		r.cancel()
	}
	// Do not make the authenticated API wait for a stalled response body or
	// DNS operation. Cleanup is serialized after every runner has stopped, so
	// a cancellation can never race a worker's final write.
	cleanup := func() {
		failed := 0
		defer func() {
			if failed > 0 {
				m.emit.Emit("removal:failed", failed)
			}
		}()
		for _, r := range stop {
			<-r.done
		}
		for _, file := range files {
			if file.runner != nil && file.runner.stagedName != "" {
				file.job.Filename = file.runner.stagedName
			} else if file.partial && !file.job.Probed {
				continue
			}
			partial, err := partialName(&file.job)
			if err != nil {
				failed++
				continue
			}
			root, err := m.openJobRoot(&file.job, false)
			if err != nil {
				if !errors.Is(err, fs.ErrNotExist) {
					failed++
				}
				continue
			}
			name := file.job.Filename
			if file.partial {
				name = partial
			}
			if err := root.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
				failed++
			}
			_ = root.Close()
		}
	}
	if len(stop) > 0 {
		go cleanup()
	} else {
		cleanup()
	}
	m.emit.Emit(EventRemoved, ids)
	if len(exports) > 0 {
		m.emit.Emit(EventDeleteExport, exports)
	}
	for _, b := range emptyBatches {
		m.emit.Emit(EventBatchDel, b)
	}
	m.kick()
}

func (m *Manager) batchHasJobsLocked(bid string) bool {
	for _, j := range m.jobs {
		if j.BatchID == bid {
			return true
		}
	}
	return false
}

// BatchJobIDs lists the jobs of a batch in order.
func (m *Manager) BatchJobIDs(batchID string) []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	var ids []string
	for _, id := range m.order {
		if m.jobs[id].BatchID == batchID {
			ids = append(ids, id)
		}
	}
	return ids
}

// RetryFailed re-queues the failed jobs of a batch (or all failed jobs when
// batchID is empty).
func (m *Manager) RetryFailed(batchID string) {
	m.mu.Lock()
	var ids []string
	for _, id := range m.order {
		j := m.jobs[id]
		if j.Status == StatusFailed && (batchID == "" || j.BatchID == batchID) {
			ids = append(ids, id)
		}
	}
	m.mu.Unlock()
	m.Resume(ids)
}

// UpdateSettings replaces settings and applies them live.
func (m *Manager) UpdateSettings(s Settings) Settings {
	m.mu.Lock()
	if s.MaxActive <= 0 {
		s.MaxActive = 1
	}
	if s.DefaultConnections <= 0 {
		s.DefaultConnections = 1
	}
	s.DefaultConnections = min(s.DefaultConnections, 32)
	if s.PerHostLimit <= 0 {
		s.PerHostLimit = 32
	}
	s.PerHostLimit = min(s.PerHostLimit, 128)
	if s.GlobalConnectionLimit <= 0 {
		s.GlobalConnectionLimit = 32
	}
	s.GlobalConnectionLimit = min(s.GlobalConnectionLimit, 256)
	if s.DownloadDir == "" {
		s.DownloadDir = m.settings.DownloadDir
	}
	s.DownloadDir = expandHome(s.DownloadDir)
	m.settings = s
	m.dirty = true
	m.mu.Unlock()
	m.connMu.Lock()
	m.wakeConnectionsLocked()
	m.connMu.Unlock()
	m.limiter.SetRate(s.SpeedLimit)
	m.emit.Emit(EventSettings, s)
	m.kick()
	return s
}

// SetSpeedLimit is a shortcut used by the header profile switcher.
func (m *Manager) SetSpeedLimit(bps int64) {
	s := m.settingsCopy()
	s.SpeedLimit = bps
	m.UpdateSettings(s)
}

// Reorder moves the given job to a new position within the list.
func (m *Manager) Reorder(ids []string) {
	m.mu.Lock()
	for i, id := range ids {
		if j, ok := m.jobs[id]; ok {
			j.Position = i
		}
	}
	m.sortLocked()
	m.dirty = true
	m.mu.Unlock()
	m.kick()
}

func (m *Manager) sortLocked() {
	slices.SortStableFunc(m.order, func(a, b string) int { return m.jobs[a].Position - m.jobs[b].Position })
}

// ---------- scheduling ----------

func (m *Manager) schedule() {
	m.mu.Lock()
	if m.closing {
		m.mu.Unlock()
		return
	}
	active := len(m.runners)
	perBatch := map[string]int{}
	for id := range m.runners {
		j := m.jobs[id]
		if j == nil {
			continue // a removed runner is still winding down
		}
		if b := j.BatchID; b != "" {
			perBatch[b]++
		}
	}
	var start []Job
	var pending []*runner
	for _, id := range m.order {
		if active >= m.settings.MaxActive {
			break
		}
		j := m.jobs[id]
		if j.Status != StatusQueued || m.runners[id] != nil {
			continue
		}
		if b := m.batches[j.BatchID]; b != nil {
			limit := b.MaxParallel
			if b.Sequential {
				limit = 1
			}
			if perBatch[b.ID] >= limit {
				continue
			}
			perBatch[b.ID]++
		}
		r := newRunner(m, j)
		m.runners[id] = r
		j.Status = StatusProbing
		j.Error = ""
		active++
		start = append(start, *j)
		pending = append(pending, r)
	}
	m.mu.Unlock()
	for _, j := range start {
		m.emit.Emit(EventJob, j)
	}
	for _, r := range pending {
		go r.run()
	}
}

// applyProbe stores probe results and flips the job to downloading.
func (m *Manager) applyProbe(id string, pj *Job, fresh bool) {
	m.mu.Lock()
	j, ok := m.jobs[id]
	if !ok {
		m.mu.Unlock()
		return
	}
	j.Filename, j.Category = pj.Filename, pj.Category
	j.FinalURL, j.Size, j.Resumable, j.Probed = pj.FinalURL, pj.Size, pj.Resumable, true
	j.ETag, j.LastModified, j.ContentType = pj.ETag, pj.LastModified, pj.ContentType
	if fresh {
		j.Segments, j.Downloaded = nil, 0
	}
	if j.Status == StatusProbing {
		j.Status = StatusDownloading
	}
	m.dirty = true
	v := m.jobViewLocked(id)
	m.mu.Unlock()
	m.emit.Emit(EventJob, v)
}

func (m *Manager) setSize(id string, size int64) {
	m.mu.Lock()
	if j, ok := m.jobs[id]; ok {
		j.Size = size
	}
	m.mu.Unlock()
}

func (m *Manager) syncRunnerLocked(id string, r *runner) {
	if j, ok := m.jobs[id]; ok {
		j.Segments = r.segments()
		j.Downloaded = r.downloaded.Load()
	}
}

func (m *Manager) finishRunner(r *runner, err error) {
	m.mu.Lock()
	delete(m.runners, r.id)
	j, ok := m.jobs[r.id]
	if !ok {
		m.mu.Unlock()
		m.kick()
		return
	}
	m.syncRunnerLocked(r.id, r)
	canceled := r.ctx.Err() != nil && (err == nil || errors.Is(err, context.Canceled))
	switch {
	case canceled:
		// Paused, removed or shutting down: status already set by the caller.
		if j.Status.IsActive() {
			j.Status = StatusPaused
		}
	case errors.Is(err, errRangeIgnored):
		j.SingleConn = true
		j.Segments, j.Downloaded = nil, 0
		j.Status = StatusQueued
	case err != nil:
		j.Status = StatusFailed
		j.Error = TransferError(err)
		j.Retries++
	default:
		if ferr := m.finalizeLocked(j, r.stagedInfo); ferr != nil {
			j.Status = StatusFailed
			j.Error = ferr.Error()
		} else {
			j.Status = StatusCompleted
			m.transfers.completed.Add(1)
			j.CompletedAt = now()
			j.ExportPending = true
			j.Downloaded = max(j.Downloaded, j.Size)
			j.Error = ""
		}
	}
	m.dirty = true
	v := m.jobViewLocked(r.id)
	m.mu.Unlock()
	m.emit.Emit(EventJob, v)
	if v.Status == StatusCompleted {
		m.persist()
		m.emit.Emit(EventDone, v)
	}
	m.kick()
}

func (m *Manager) finalizeLocked(j *Job, written os.FileInfo) error {
	part, err := partialName(j)
	if err != nil {
		return err
	}
	root, err := m.openJobRoot(j, false)
	if err != nil {
		return err
	}
	defer root.Close()
	info, err := root.Lstat(part)
	if err != nil {
		return err
	}
	if written == nil || !info.Mode().IsRegular() || !os.SameFile(written, info) {
		return errors.New("partial download changed before finalization")
	}

	name := j.Filename
	for range 16 {
		err = moveCompleted(root, part, name)
		if !errors.Is(err, fs.ErrExist) {
			if err == nil {
				j.Filename = name
			}
			return err
		}
		name = uniqueName(j.Dir, j.Filename)
	}
	return errors.New("could not reserve a destination for the completed download")
}

func (m *Manager) tickProgress() {
	m.mu.Lock()
	if len(m.runners) == 0 {
		m.mu.Unlock()
		return
	}
	t := time.Now()
	out := make([]Progress, 0, len(m.runners))
	for id, r := range m.runners {
		j := m.jobs[id]
		if j == nil {
			continue // Remove may have detached the job before its runner exits
		}
		d := r.downloaded.Load()
		p := Progress{
			ID: id, Status: j.Status, Downloaded: d, Size: j.Size,
			ElapsedSeconds: elapsedSinceAdded(j.CreatedAt, t.UnixMilli()),
			Segments:       r.segments(), Conns: int(r.conns.Load()),
		}
		if rs := r.routesPtr.Load(); rs != nil {
			p.Paths = rs.stats(t, j.Status == StatusDownloading && p.Conns > 0)
			if m.diagnostics.Load() {
				owned := r.ownedRanges()
				for i := range p.Paths {
					ranges := owned[p.Paths[i].ID]
					p.Paths[i].OwnedRanges = &ranges
				}
			}
			p.Conns = 0
			for _, path := range p.Paths {
				p.Speed += path.Speed
				p.Conns += path.Conns
			}
		}
		out = append(out, p)
	}
	m.mu.Unlock()
	m.emit.Emit(EventProgress, out)
}

// ---------- helpers ----------

// NewID returns a random identifier for jobs, batches and profiles.
func NewID() string { return newID() }

func newID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func expandHome(p string) string {
	if strings.HasPrefix(p, "~/") || p == "~" {
		home, _ := os.UserHomeDir()
		return filepath.Join(home, strings.TrimPrefix(p, "~"))
	}
	return p
}

// FilenameFromURLString guesses a filename before probing.
func FilenameFromURLString(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "download"
	}
	return FilenameFromResponse("", u, "")
}
