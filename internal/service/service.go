// Package service exposes download operations to the Android loopback API.
package service

import (
	"context"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/StrStark/advance-download-manager/internal/batch"
	"github.com/StrStark/advance-download-manager/internal/core"
	"github.com/StrStark/advance-download-manager/internal/diskspace"
	"github.com/StrStark/advance-download-manager/internal/links"
	"github.com/StrStark/advance-download-manager/internal/netpath"
	"github.com/StrStark/advance-download-manager/internal/version"
)

// Event names emitted by the service itself (the engine's are in core).
const (
	EventProbeResult = "probe:result"
	EventExternal    = "external:urls"
)

// Service wraps a Manager with UI-facing operations.
type Service struct {
	M      *core.Manager
	router *netpath.Router
	ctx    context.Context
	emit   func(name string, data any)
}

func New(m *core.Manager) *Service {
	r := netpath.New(m.Settings)
	m.SetRouter(r)
	return &Service{M: m, router: r, ctx: context.Background(), emit: func(string, any) {}}
}

// Close releases cached network transports after the manager has stopped.
func (s *Service) Close() {
	s.router.Close()
}

// Attach connects the service to a running UI and starts the engine.
func (s *Service) Attach(ctx context.Context, emit func(string, any)) error {
	s.ctx, s.emit = ctx, emit
	if err := s.M.Start(ctx); err != nil {
		return err
	}
	return nil
}

// AppInfo describes the running build for the About screen.
type AppInfo struct {
	Version string `json:"version"`
	OS      string `json:"os"`
	Arch    string `json:"arch"`
	RepoURL string `json:"repoUrl"`
}

func (s *Service) AppInfo() AppInfo {
	return AppInfo{
		Version: version.Version, OS: runtime.GOOS, Arch: runtime.GOARCH,
		RepoURL: "https://github.com/" + version.Repo,
	}
}

// Emit sends an event to the attached UI.
func (s *Service) Emit(name string, data any) { s.emit(name, data) }

func (s *Service) GetState() core.State {
	state := s.M.Snapshot()
	for i := range state.Jobs {
		state.Jobs[i] = state.Jobs[i].PublicView()
	}
	return state
}

// Probe checks a URL using the selected direct network route.
func (s *Service) Probe(rawURL string, headers map[string]string) core.ProbeResult {
	ctx, cancel := context.WithTimeout(s.ctx, 20*time.Second)
	defer cancel()
	rawURL = strings.TrimSpace(rawURL)
	if strings.HasPrefix(strings.ToLower(rawURL), "http://") || strings.HasPrefix(strings.ToLower(rawURL), "ftp://") {
		return core.ProbeResult{URL: rawURL, Size: -1, Error: "Unencrypted downloads cannot be previewed before confirmation"}
	}
	route := core.Route{Client: s.M.Client()}
	if rs, err := s.router.Routes(rawURL); err == nil && len(rs) > 0 {
		route = rs[0]
	} else if err != nil {
		return core.ProbeResult{URL: rawURL, Size: -1, Error: err.Error()}
	}
	r, err := s.M.ProbeOnRoute(ctx, route, rawURL, headers)
	if err != nil {
		r.Error = core.TransferError(err)
	}
	return r
}

type probeEvent struct {
	Session string           `json:"session"`
	Index   int              `json:"index"`
	Result  core.ProbeResult `json:"result"`
}

// ProbeMany checks URLs with a small worker pool and streams each result as
// a "probe:result" event.
func (s *Service) ProbeMany(session string, urls []string) {
	go func() {
		jobs := make(chan int)
		var wg sync.WaitGroup
		for range min(8, len(urls)) {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for i := range jobs {
					s.emit(EventProbeResult, probeEvent{Session: session, Index: i, Result: s.Probe(urls[i], nil)})
				}
			}()
		}
		for i := range urls {
			jobs <- i
		}
		close(jobs)
		wg.Wait()
	}()
}

// ParseImport parses a user-selected link list from the Android WebView.
func (s *Service) ParseImport(name, content string) ([]batch.Item, error) {
	return batch.ParseFile(name, strings.NewReader(content))
}

func (s *Service) DiskFree(dir string) (uint64, error) { return diskspace.Free(dir) }

func (s *Service) EditPaused(req core.EditRequest) (core.EditResult, error) {
	return s.M.EditPaused(s.ctx, req)
}

func (s *Service) AddDownload(req core.AddRequest) (core.Job, error) {
	job, err := s.M.Add(req)
	return job.PublicView(), err
}

func (s *Service) CreateBatch(req core.BatchRequest) (core.Batch, error) { return s.M.AddBatch(req) }

func (s *Service) Pause(ids []string)                    { s.M.Pause(ids) }
func (s *Service) Resume(ids []string, allowHTTP bool)   { s.M.ResumeConfirmed(ids, allowHTTP) }
func (s *Service) Remove(ids []string, deleteFiles bool) { s.M.Remove(ids, deleteFiles) }
func (s *Service) RetryFailed(batchID string)            { s.M.RetryFailed(batchID) }
func (s *Service) SetSpeedLimit(bps int64)               { s.M.SetSpeedLimit(bps) }
func (s *Service) UpdateSettings(st core.Settings) core.Settings {
	return s.M.UpdateSettings(st)
}

// ---------- network links ----------

// LinkInfo is a network link plus whether multi-link downloads use it.
type LinkInfo struct {
	links.Link
	Enabled       bool `json:"enabled"`
	PolicyBlocked bool `json:"policyBlocked"`
}

// ListLinks returns the device's network connections.
func (s *Service) ListLinks() []LinkInfo {
	st := s.M.Settings()
	active := map[string]bool{}
	for _, l := range netpath.ActiveLinks(st) {
		active[l.ID] = true
	}
	device := links.List()
	vpnDefault := false
	for _, l := range device {
		vpnDefault = vpnDefault || l.Default && l.Kind == links.VPN
	}
	out := make([]LinkInfo, 0)
	for _, l := range device {
		blocked := l.State == "policy-blocked" || (vpnDefault && l.Kind != links.VPN) ||
			(l.Kind == links.Cellular && !st.CellularConsent) || l.Kind == links.VPN
		out = append(out, LinkInfo{Link: l, Enabled: active[l.ID], PolicyBlocked: blocked})
	}
	return out
}

func (s *Service) NetworkStatus() any {
	cell := links.CellularObservation()
	if cell == "" {
		cell = "unknown"
	}
	return struct {
		Links    []LinkInfo `json:"links"`
		Cellular string     `json:"cellular"`
	}{s.ListLinks(), cell}
}
