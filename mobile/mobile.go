// Package admmobile is the Android entry point, compiled into an .aar with
// `gomobile bind`. It runs the Go engine and serves the UI on a private
// loopback port for the Android WebView.
//
// Only gomobile-friendly types (string, int, int64, bool, error, interfaces)
// appear in the exported API. Kotlin sees it as `admmobile.Admmobile`.
package admmobile

import (
	"context"
	"crypto/rand"
	"embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"time"

	"github.com/StrStark/advance-download-manager/internal/batch"
	"github.com/StrStark/advance-download-manager/internal/core"
	"github.com/StrStark/advance-download-manager/internal/httpapi"
	"github.com/StrStark/advance-download-manager/internal/links"
	"github.com/StrStark/advance-download-manager/internal/service"
)

// dist is a copy of frontend/dist, placed here by scripts/build-android.sh
// (go:embed can't reach outside the package directory).
//
//go:embed all:dist
var dist embed.FS

// Listener receives engine events that the Android side acts on
// (foreground service, notifications, media scanning). Calls arrive on
// arbitrary threads.
type Listener interface {
	// OnActiveChanged fires when the number of running downloads changes.
	OnActiveChanged(active int)
	// OnProgress fires a few times per second while downloads run.
	OnProgress(active int, bytesPerSec int64, downloaded int64, total int64, elapsedSeconds int64)
	// OnDownloadComplete fires for every finished file.
	OnDownloadComplete(id string, filename string, path string, inBatch bool, elapsedSeconds int64)
	OnDeleteExport(id string)
	// OnMultiLinkChanged tells the app whether to keep extra networks (e.g.
	// mobile data next to Wi-Fi) connected for multi-link downloads.
	OnMultiLinkChanged(enabled bool)
	OnNetworkPolicyChanged(enabled bool, cellularConsent bool)
}

type DNSResolver interface {
	Resolve(handle int64, generation int64, host string) (string, error)
}

func SetDNSResolver(resolver DNSResolver) {
	if resolver == nil {
		links.SetAndroidLookup(nil)
		return
	}
	links.SetAndroidLookup(resolver.Resolve)
}

type engine struct {
	m      *core.Manager
	state  *core.Store
	svc    *service.Service
	hub    *httpapi.Hub
	srv    *http.Server
	cancel context.CancelFunc
	url    string

	mu         sync.Mutex
	listener   Listener
	lastActive int
	pending    []string
}

var (
	mu  sync.Mutex
	eng *engine
)

// Start launches the engine and the loopback UI server, and returns the URL
// the WebView should load (it carries the current auth token). Calling it again
// returns the running instance's URL.
func Start(dataDir, downloadDir, stateKey string) (string, error) {
	mu.Lock()
	defer mu.Unlock()
	if eng != nil {
		return eng.url, nil
	}
	if dataDir == "" || downloadDir == "" {
		return "", errors.New("dataDir and downloadDir are required")
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return "", err
	}
	if err := os.MkdirAll(downloadDir, 0o700); err != nil {
		return "", err
	}
	// The engine reads these for defaults and "~" expansion.
	os.Setenv("ADM_DOWNLOAD_DIR", downloadDir)
	if os.Getenv("HOME") == "" {
		os.Setenv("HOME", dataDir)
	}

	e := &engine{hub: httpapi.NewHub()}
	store := core.NewStore(filepath.Join(dataDir, "state.json"))
	if stateKey != "" {
		key, err := base64.RawStdEncoding.DecodeString(stateKey)
		if err != nil || len(key) != 32 {
			return "", errors.New("invalid Android state encryption key")
		}
		store = core.NewEncryptedStore(filepath.Join(dataDir, "state.json"), key)
	}
	e.state = store
	e.m = core.NewManager(store, events{e})
	if runtime.GOOS == "android" {
		e.m.SetPrivateDownloadRoot(downloadDir)
	}
	e.svc = service.New(e.m)
	ctx, cancel := context.WithCancel(context.Background())
	e.cancel = cancel
	if err := e.svc.Attach(ctx, e.hub.Emit); err != nil {
		cancel()
		return "", err
	}

	token, err := randomToken()
	if err != nil {
		cancel()
		return "", err
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		cancel()
		return "", err
	}
	assets, _ := fs.Sub(dist, "dist")
	cfg := httpapi.Config{Token: token, PendingURLs: e.takePending}
	e.srv = &http.Server{Handler: httpapi.Handler(cfg, e.svc, e.hub, assets), ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = e.srv.Serve(ln) }()

	// Native-only bootstrap descriptor. Android extracts the capability and
	// loads the bare origin before handing the token to the main-frame port.
	e.url = fmt.Sprintf("http://127.0.0.1:%d/#token=%s", ln.Addr().(*net.TCPAddr).Port, token)
	eng = e
	return e.url, nil
}

// Stop pauses running downloads (they resume on next Start), saves state
// and shuts the UI server down.
func Stop() {
	mu.Lock()
	e := eng
	eng = nil
	mu.Unlock()
	if e == nil {
		return
	}
	e.m.Shutdown()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = e.srv.Shutdown(ctx)
	e.svc.Close()
	e.cancel()
}

// SetListener registers the Android callback (nil to clear).
func SetListener(l Listener) {
	if e := current(); e != nil {
		e.mu.Lock()
		e.listener = l
		e.lastActive = -1 // force an initial OnActiveChanged
		e.mu.Unlock()
		e.notifyActive(false)
		if l != nil {
			s := e.m.Settings()
			l.OnMultiLinkChanged(s.MultiLink)
			l.OnNetworkPolicyChanged(wantsCellular(s), s.CellularConsent)
		}
	}
}

// SetLinks receives the device's networks from Android as JSON:
// [{"id":"net-123","name":"wlan0","label":"Wi-Fi","kind":"wifi","handle":123,"addrs":["…"]}].
// Go can't enumerate Android networks itself, and binds sockets by handle.
func SetLinks(linksJSON string) error {
	return SetNetworkSnapshot(linksJSON, "unknown")
}

// SetNetworkSnapshot receives routes and a separate, display-only radio observation.
func SetNetworkSnapshot(linksJSON, cellular string) error {
	ls, err := decodeLinksSnapshot(linksJSON)
	if err != nil {
		return err
	}
	switch cellular {
	case "unknown", "standby", "connecting", "disconnected", "policy-blocked":
	default:
		return errors.New("invalid Android cellular observation")
	}
	links.SetAndroidSnapshot(ls, cellular)
	if e := current(); e != nil {
		e.hub.Emit("links", ls)
	}
	return nil
}

func decodeLinksSnapshot(raw string) ([]links.Link, error) {
	var ls []links.Link
	if err := json.Unmarshal([]byte(raw), &ls); err != nil {
		return nil, fmt.Errorf("invalid Android network snapshot: %w", err)
	}
	if ls == nil {
		return nil, errors.New("Android network snapshot must be an array")
	}
	for _, link := range ls {
		if link.ID == "" || link.Handle == 0 {
			return nil, errors.New("Android network snapshot contains an invalid link")
		}
	}
	return ls, nil
}

// OpenURLs hands shared text (from the Android share sheet) to the UI. Links
// are extracted; if no UI is connected yet they wait until it asks.
func OpenURLs(text string) {
	e := current()
	if e == nil {
		return
	}
	urls := batch.ExtractURLs(text)
	if len(urls) == 0 {
		return
	}
	if e.hub.Clients() > 0 {
		e.hub.Emit(service.EventExternal, urls)
		return
	}
	e.mu.Lock()
	e.pending = append(e.pending, urls...)
	e.mu.Unlock()
}

// PauseAll pauses every running or queued download (notification action).
func PauseAll() {
	if e := current(); e != nil {
		var ids []string
		for _, j := range e.m.Snapshot().Jobs {
			if j.Status.IsActive() || j.Status == core.StatusQueued {
				ids = append(ids, j.ID)
			}
		}
		e.m.Pause(ids)
	}
}

// PauseForExit is called off the UI thread. Leave the manager alive and
// confirm its own periodic checkpoint after the last worker has stopped.
func PauseForExit() bool {
	e := current()
	if e == nil || e.state == nil {
		return false
	}
	PauseAll()
	deadline := time.Now().Add(8 * time.Second)
	for e == current() && time.Now().Before(deadline) {
		if e.m.ActiveCount() != 0 {
			time.Sleep(50 * time.Millisecond)
			continue
		}
		if e.m.HasQueued() {
			return false
		}
		saved, err := e.state.Load()
		if err != nil {
			return false
		}
		if exitCheckpointMatches(e.m.Snapshot(), saved) {
			return true
		}
		time.Sleep(250 * time.Millisecond)
	}
	return false
}

func exitCheckpointMatches(live, saved core.State) bool {
	paused := make(map[string]core.Job)
	for _, j := range saved.Jobs {
		if j.Status.IsActive() || j.Status == core.StatusQueued {
			return false
		}
		if j.Status == core.StatusPaused {
			paused[j.ID] = j
		}
	}
	for _, j := range live.Jobs {
		if j.Status.IsActive() || j.Status == core.StatusQueued {
			return false
		}
		if j.Status == core.StatusPaused {
			old, ok := paused[j.ID]
			if !ok || old.Downloaded != j.Downloaded || old.Filename != j.Filename ||
				old.URL != j.URL || !slices.Equal(old.Segments, j.Segments) {
				return false
			}
		}
	}
	return true
}

// ResumeAll resumes every paused download.
func ResumeAll() {
	if e := current(); e != nil {
		var ids []string
		for _, j := range e.m.Snapshot().Jobs {
			if j.Status == core.StatusPaused {
				ids = append(ids, j.ID)
			}
		}
		e.m.Resume(ids)
	}
}

// ActiveCount is the number of downloads currently running.
func ActiveCount() int {
	if e := current(); e != nil {
		return e.m.ActiveCount()
	}
	return 0
}

// HasQueued reports whether another queued download can take over the service.
func HasQueued() bool {
	if e := current(); e != nil {
		return e.m.HasQueued()
	}
	return false
}

// TransferCounters exposes only aggregate traffic, never filenames or URLs.
func TransferCounters() string {
	if e := current(); e != nil {
		data, _ := json.Marshal(e.m.TransferCounters())
		return string(data)
	}
	return ""
}

// DestinationProof binds a completed export to the user's destination check.
func DestinationProof(id string) string {
	if e := current(); e != nil {
		if j, ok := e.m.Job(id); ok && j.Status == core.StatusCompleted {
			return j.DestinationProof
		}
	}
	return ""
}

// RenameCompleted is native-only. Android has verified the exported file.
func RenameCompleted(id, previous, name string) error {
	if e := current(); e != nil {
		return e.m.RenameCompleted(id, previous, name)
	}
	return errors.New("engine unavailable")
}

// CompletedPath returns the file path of a finished download, or "".
func CompletedPath(id string) string {
	if e := current(); e != nil {
		if j, ok := e.m.Job(id); ok && j.Status == core.StatusCompleted {
			return j.Path()
		}
	}
	return ""
}

// CompletedIDs returns the IDs eligible for retrying a native export.
func CompletedIDs() string {
	ids := make([]string, 0)
	if e := current(); e != nil {
		for _, j := range e.m.Snapshot().Jobs {
			if j.Status == core.StatusCompleted && j.ExportPending {
				ids = append(ids, j.ID)
			}
		}
	}
	data, _ := json.Marshal(ids)
	return string(data)
}

func wantsCellular(s core.Settings) bool {
	if len(s.Links) == 0 {
		return s.MultiLink
	}
	for _, id := range s.Links {
		if id == "kind:cellular" {
			return true
		}
		if link, ok := links.Find(id); ok && link.Kind == links.Cellular {
			return true
		}
	}
	return false
}

// ---------- internals ----------

func current() *engine {
	mu.Lock()
	defer mu.Unlock()
	return eng
}

func (e *engine) takePending() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	p := e.pending
	e.pending = nil
	return p
}

func (e *engine) getListener() Listener {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.listener
}

func (e *engine) notifyActive(force bool) {
	n := e.m.ActiveCount()
	e.mu.Lock()
	l := e.listener
	changed := n != e.lastActive
	e.lastActive = n
	e.mu.Unlock()
	if l != nil && (changed || force) {
		l.OnActiveChanged(n)
	}
}

// events tees engine events to the web UI and to the Android listener.
type events struct{ e *engine }

func (x events) Emit(name string, data any) {
	e := x.e
	if job, ok := data.(core.Job); ok {
		e.hub.Emit(name, job.PublicView())
	} else {
		e.hub.Emit(name, data)
	}
	l := e.getListener()
	if l == nil {
		return
	}
	switch name {
	case core.EventProgress:
		if list, ok := data.([]core.Progress); ok {
			var speed float64
			var done, total int64
			elapsed := int64(-1)
			var active int
			allSizesKnown := true
			for _, p := range list {
				if !p.Status.IsActive() {
					continue
				}
				active++
				elapsed = max(elapsed, p.ElapsedSeconds)
				speed += p.Speed
				done += p.Downloaded
				if p.Size > 0 {
					total += p.Size
				} else {
					allSizesKnown = false
				}
			}
			if !allSizesKnown {
				total = 0 // An aggregate percentage is undefined if any size is unknown.
			}
			l.OnProgress(active, int64(speed), done, total, elapsed)
		}
	case core.EventDone:
		if j, ok := data.(core.Job); ok {
			l.OnDownloadComplete(j.ID, j.Filename, j.Path(), j.BatchID != "", j.TotalSeconds())
		}
	case core.EventDeleteExport:
		if ids, ok := data.([]string); ok {
			for _, id := range ids {
				l.OnDeleteExport(id)
			}
		}
	case core.EventSettings:
		if s, ok := data.(core.Settings); ok {
			l.OnMultiLinkChanged(s.MultiLink)
			l.OnNetworkPolicyChanged(wantsCellular(s), s.CellularConsent)
		}
	}
	if name == core.EventJob || name == core.EventProgress || name == core.EventRemoved {
		e.notifyActive(name == core.EventRemoved)
	}
}

func randomToken() (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}
