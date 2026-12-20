// Package httpapi exposes the Android service over authenticated loopback
// HTTP: JSON RPC, server-sent events, and embedded UI assets.
package httpapi

import (
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"sync"
	"time"

	"github.com/StrStark/advance-download-manager/internal/core"
	"github.com/StrStark/advance-download-manager/internal/service"
)

// ---------- HTTP ----------

// Config controls how the API is exposed.
type Config struct {
	// Token is the bearer capability for the API. Embedded UI assets carry no secrets.
	Token string
	// PendingURLs returns (once) links handed to the app before the UI loaded.
	PendingURLs func() []string
}

// Handler serves the UI assets and the API for svc. Events emitted through
// hub are streamed to the Android WebView.
func Handler(cfg Config, svc *service.Service, hub *Hub, assets fs.FS) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/ping", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"kind": "android"})
	})
	mux.HandleFunc("GET /api/events", hub.serve)
	mux.HandleFunc("POST /api/call/{method}", func(w http.ResponseWriter, r *http.Request) {
		var args []json.RawMessage
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<20)).Decode(&args); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "bad request body"})
			return
		}
		res, err := dispatch(cfg, svc, r.PathValue("method"), args)
		if err != nil {
			writeJSON(w, http.StatusOK, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"result": res})
	})
	root := http.NewServeMux()
	api := withAuth(cfg, mux)
	root.Handle("/api", api)
	root.Handle("/api/", api)
	static := http.FileServerFS(assets)
	root.Handle("GET /assets/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		info, err := fs.Stat(assets, r.URL.Path[1:])
		if err != nil || !info.Mode().IsRegular() {
			http.NotFound(w, r)
			return
		}
		static.ServeHTTP(w, r)
	}))
	root.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		http.ServeFileFS(w, r, assets, "index.html")
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; frame-src 'none'; frame-ancestors 'none'; object-src 'none'; base-uri 'none'; form-action 'none'")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		root.ServeHTTP(w, r)
	})
}

func withAuth(cfg Config, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Snapshots and event payloads can contain signed URLs and private headers.
		w.Header().Set("Cache-Control", "no-store")
		if cfg.Token == "" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		const prefix = "Bearer "
		if auth := r.Header.Get("Authorization"); len(auth) > len(prefix) && auth[:len(prefix)] == prefix && eq(auth[len(prefix):], cfg.Token) {
			next.ServeHTTP(w, r)
			return
		}
		http.Error(w, "unauthorized", http.StatusUnauthorized)
	})
}

func eq(a, b string) bool { return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// ---------- RPC ----------

func arg[T any](args []json.RawMessage, i int) (T, error) {
	var v T
	if i >= len(args) {
		return v, fmt.Errorf("missing argument %d", i+1)
	}
	err := json.Unmarshal(args[i], &v)
	return v, err
}

// dispatch maps retained Android RPC methods to the service.
func dispatch(cfg Config, s *service.Service, method string, a []json.RawMessage) (any, error) {
	switch method {
	case "GetState":
		return s.GetState(), nil
	case "PendingURLs":
		if cfg.PendingURLs != nil {
			if urls := cfg.PendingURLs(); urls != nil {
				return urls, nil
			}
		}
		return []string{}, nil
	case "Probe":
		u, err := arg[string](a, 0)
		if err != nil {
			return nil, err
		}
		h, _ := arg[map[string]string](a, 1)
		return s.Probe(u, h), nil
	case "ProbeMany":
		session, err := arg[string](a, 0)
		if err != nil {
			return nil, err
		}
		urls, err := arg[[]string](a, 1)
		if err != nil {
			return nil, err
		}
		s.ProbeMany(session, urls)
		return nil, nil
	case "ParseImport":
		name, err := arg[string](a, 0)
		if err != nil {
			return nil, err
		}
		content, err := arg[string](a, 1)
		if err != nil {
			return nil, err
		}
		return s.ParseImport(name, content)
	case "DiskFree":
		d, err := arg[string](a, 0)
		if err != nil {
			return nil, err
		}
		return s.DiskFree(d)
	case "EditPaused":
		req, err := arg[core.EditRequest](a, 0)
		if err != nil {
			return nil, err
		}
		return s.EditPaused(req)
	case "ResolveTargets":
		items, err := arg[[]core.AddRequest](a, 0)
		if err != nil {
			return nil, err
		}
		return core.ResolveTargets(items), nil
	case "AddDownload":
		req, err := arg[core.AddRequest](a, 0)
		if err != nil {
			return nil, err
		}
		return s.AddDownload(req)
	case "CreateBatch":
		req, err := arg[core.BatchRequest](a, 0)
		if err != nil {
			return nil, err
		}
		return s.CreateBatch(req)
	case "Pause", "Resume":
		ids, err := arg[[]string](a, 0)
		if err != nil {
			return nil, err
		}
		if method == "Pause" {
			s.Pause(ids)
		} else {
			allowHTTP, _ := arg[bool](a, 1)
			s.Resume(ids, allowHTTP)
		}
		return nil, nil
	case "Remove":
		ids, err := arg[[]string](a, 0)
		if err != nil {
			return nil, err
		}
		del, _ := arg[bool](a, 1)
		s.Remove(ids, del)
		return nil, nil
	case "RetryFailed":
		b, err := arg[string](a, 0)
		s.RetryFailed(b)
		return nil, err
	case "SetSpeedLimit":
		bps, err := arg[int64](a, 0)
		s.SetSpeedLimit(bps)
		return nil, err
	case "AppInfo":
		return s.AppInfo(), nil
	case "ListLinks":
		return s.ListLinks(), nil
	case "NetworkStatus":
		return s.NetworkStatus(), nil
	case "UpdateSettings":
		st, err := arg[core.Settings](a, 0)
		if err != nil {
			return nil, err
		}
		return s.UpdateSettings(st), nil
	}
	return nil, fmt.Errorf("unknown method %q", method)
}

// ---------- server-sent events ----------

// Hub fans events out to connected WebViews over server-sent events.
type Hub struct {
	mu      sync.Mutex
	clients map[chan []byte]struct{}
}

// Clients is the number of connected UIs.
func (h *Hub) Clients() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.clients)
}

func NewHub() *Hub { return &Hub{clients: map[chan []byte]struct{}{}} }

// Emit implements core.Emitter and the service emit func.
func (h *Hub) Emit(name string, data any) {
	b, err := json.Marshal(map[string]any{"name": name, "data": data})
	if err != nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for c := range h.clients {
		select {
		case c <- b:
		default:
			// Too slow: drop the client. The WebView reconnects and resyncs.
			delete(h.clients, c)
			close(c)
		}
	}
}

func (h *Hub) serve(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	c := make(chan []byte, 512)
	h.mu.Lock()
	h.clients[c] = struct{}{}
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		if _, ok := h.clients[c]; ok {
			delete(h.clients, c)
			close(c)
		}
		h.mu.Unlock()
	}()

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("X-Accel-Buffering", "no")
	fmt.Fprint(w, ": connected\n\n")
	flusher.Flush()
	ping := time.NewTicker(5 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-ping.C:
			fmt.Fprint(w, ": ping\n\n")
			flusher.Flush()
		case b, ok := <-c:
			if !ok {
				return
			}
			fmt.Fprintf(w, "data: %s\n\n", b)
			flusher.Flush()
		}
	}
}
