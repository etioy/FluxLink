// Package netpath selects network links for downloads and caches direct
// HTTP clients bound to those links. It implements core.Router.
package netpath

import (
	"fmt"
	"net/http"
	"strings"
	"sync"

	"github.com/StrStark/advance-download-manager/internal/core"
	"github.com/StrStark/advance-download-manager/internal/links"
	"github.com/StrStark/advance-download-manager/internal/nettransport"
)

// Router builds and caches one direct HTTP client per network link.
type Router struct {
	settings func() core.Settings
	selectMu sync.Mutex

	mu    sync.Mutex
	cache map[string]*entry
}

type entry struct {
	client    *http.Client
	transport *http.Transport
}

func New(settings func() core.Settings) *Router {
	return &Router{settings: settings, cache: map[string]*entry{}}
}

// Routes implements core.Router.
func (r *Router) Routes(_ string) ([]core.Route, error) {
	r.selectMu.Lock()
	defer r.selectMu.Unlock()
	s := r.settings()
	available := links.List()
	r.invalidateStale(available)

	var ls []*links.Link
	for _, l := range activeLinks(s, available) {
		l := l
		ls = append(ls, &l)
	}
	if len(ls) == 0 && !links.IsProvided() && !s.MultiLink && len(s.Links) == 0 {
		ls = []*links.Link{nil} // one link: let the OS route as usual
	}
	if len(ls) == 0 {
		return nil, core.ErrNoRoute
	}

	var out []core.Route
	for _, l := range ls {
		c := r.client(l)
		rt := core.Route{ID: "default", Client: c, Close: c.CloseIdleConnections}
		if l != nil {
			rt.ID, rt.Label, rt.Kind = l.ID, l.Label, string(l.Kind)
			rt.Generation = l.Generation
		}
		out = append(out, rt)
	}
	return out, nil
}

// Close shuts down every cached transport.
func (r *Router) Close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	for k, e := range r.cache {
		e.transport.CloseIdleConnections()
		delete(r.cache, k)
	}
}

func (r *Router) client(l *links.Link) *http.Client {
	key := transportKey(l)
	r.mu.Lock()
	defer r.mu.Unlock()
	if e, ok := r.cache[key]; ok {
		return e.client
	}
	t := nettransport.NewDirect(l)
	e := &entry{
		client:    &http.Client{Transport: t, CheckRedirect: core.SafeRedirect},
		transport: t,
	}
	r.cache[key] = e
	return e.client
}

func transportKey(l *links.Link) string {
	if l == nil {
		return "direct"
	}
	return fmt.Sprintf("%s|%s|%d|%d|%s|%s", l.ID, l.Name, l.Handle, l.Generation,
		strings.Join(l.DNSServers, ","), strings.Join(l.Addrs, ","))
}

func (r *Router) invalidateStale(available []links.Link) {
	keys := map[string]bool{"direct": true}
	for _, l := range available {
		if routable(l) {
			keys[transportKey(&l)] = true
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for key, e := range r.cache {
		if keys[key] {
			continue
		}
		e.transport.CloseIdleConnections()
		delete(r.cache, key)
	}
}

// ActiveLinks returns the links a download should use when multi-link is on:
// the user's selection, or every connected non-VPN link. It returns nothing
// when multi-link is off.
func ActiveLinks(s core.Settings) []links.Link {
	return activeLinks(s, links.List())
}

func activeLinks(s core.Settings, available []links.Link) []links.Link {
	if !links.IsProvided() && !s.MultiLink && len(s.Links) == 0 {
		return nil
	}
	var out []links.Link
	for _, l := range available {
		if l.Default && l.Kind == links.VPN {
			// Android selected a VPN. Do not bind to its underlying networks.
			return nil
		}
	}
	for _, l := range available {
		if Enabled(s, l) {
			out = append(out, l)
			if !s.MultiLink && len(s.Links) > 0 {
				break
			}
		}
	}
	return out
}

func routable(l links.Link) bool {
	return l.State == "" || l.State == "connected" ||
		(l.State == "requested" && l.Kind == links.Cellular && l.Handle != 0)
}

// Enabled reports whether l takes part in multi-link downloads.
func Enabled(s core.Settings, l links.Link) bool {
	if !routable(l) {
		return false
	}
	if l.Handle != 0 && l.Kind == links.Cellular && !s.CellularConsent {
		return false
	}
	if l.Kind == links.VPN {
		return false
	}
	if len(s.Links) == 0 {
		if links.IsProvided() && !s.MultiLink {
			return l.Default
		}
		return true
	}
	for _, id := range s.Links {
		if id == l.ID || id == "kind:"+string(l.Kind) {
			return true
		}
	}
	return false
}
