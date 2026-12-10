package netpath

import (
	"testing"

	"github.com/StrStark/advance-download-manager/internal/core"
	"github.com/StrStark/advance-download-manager/internal/links"
)

func TestCellularStandbyDoesNotCreateAnEligibleRoute(t *testing.T) {
	wifi := links.Link{ID: "wifi", Kind: links.WiFi, Handle: 10, State: "connected", Default: true}
	links.SetAndroidSnapshot([]links.Link{wifi}, "standby")
	if got := links.CellularObservation(); got != "standby" {
		t.Fatalf("idle observation = %q", got)
	}
	s := core.Settings{MultiLink: true, CellularConsent: true, Links: []string{"kind:wifi", "kind:cellular"}}
	router := New(func() core.Settings { return s })
	defer router.Close()
	routes, err := router.Routes("")
	if err != nil || len(routes) != 1 || routes[0].ID != wifi.ID {
		t.Fatalf("standby observation affected eligible routes: %v, %v", routes, err)
	}
	s.MultiLink = false
	s.Links = []string{"kind:cellular"}
	if _, err := router.Routes(""); err != core.ErrNoRoute {
		t.Fatalf("cellular-only standby job must wait for a real network: %v", err)
	}
}

func TestRoutes(t *testing.T) {
	links.SetProvided([]links.Link{
		{ID: "eth0", Name: "eth0", Label: "Ethernet (eth0)", Kind: links.Ethernet, Default: true},
		{ID: "wlan0", Name: "wlan0", Label: "Wi-Fi (wlan0)", Kind: links.WiFi},
		{ID: "tun0", Name: "tun0", Label: "VPN (tun0)", Kind: links.VPN},
	})
	s := core.Settings{}
	r := New(func() core.Settings { return s })
	defer r.Close()

	rs, err := r.Routes("https://example.com/f")
	if err != nil || len(rs) != 1 || rs[0].ID != "eth0" {
		t.Fatalf("single direct route expected: %+v %v", rs, err)
	}

	s.MultiLink = true
	rs, _ = r.Routes("https://example.com/f")
	if len(rs) != 2 || rs[0].ID != "eth0" || rs[1].ID != "wlan0" {
		t.Fatalf("expected eth0+wlan0 (VPN excluded by default): %+v", rs)
	}

	s.Links = []string{"wlan0", "tun0"}
	rs, _ = r.Routes("https://example.com/f")
	if len(rs) != 1 || rs[0].Label != "Wi-Fi (wlan0)" {
		t.Fatalf("legacy VPN selection should only route over the selected Wi-Fi: %+v", rs)
	}

	s.MultiLink, s.Links = false, nil
	a, _ := r.Routes("https://example.com/a")
	b, _ := r.Routes("https://example.com/b")
	if a[0].Client != b[0].Client {
		t.Fatal("client should be reused")
	}
}

func TestExplicitSingleRouteNeverFallsBackToDefault(t *testing.T) {
	links.SetProvided([]links.Link{{ID: "wlan0", Name: "wlan0", Kind: links.WiFi}})
	s := core.Settings{Links: []string{"wlan0"}}
	r := New(func() core.Settings { return s })
	defer r.Close()
	rs, err := r.Routes("https://example.com/f")
	if err != nil || len(rs) != 1 || rs[0].ID != "wlan0" {
		t.Fatalf("explicit route was not honored: %+v %v", rs, err)
	}
	s.Links = []string{"cellular-missing"}
	if _, err := r.Routes("https://example.com/f"); err == nil {
		t.Fatal("missing explicit route must fail closed")
	}
}

func TestAndroidCellularConsentAndRecoveredGeneration(t *testing.T) {
	wifi := links.Link{ID: "wifi", Kind: links.WiFi, Handle: 10, State: "connected", Default: true}
	cell := links.Link{ID: "cell", Kind: links.Cellular, Handle: 20, State: "connected", Generation: 1}
	links.SetProvided([]links.Link{wifi, cell})
	s := core.Settings{MultiLink: true, Links: []string{"kind:wifi", "kind:cellular"}}
	router := New(func() core.Settings { return s })
	defer router.Close()
	routes, err := router.Routes("")
	if err != nil || len(routes) != 1 || routes[0].ID != wifi.ID {
		t.Fatalf("unconsented carrier route: %v, %v", routes, err)
	}
	wifiClient := routes[0].Client
	s.CellularConsent = true
	routes, err = router.Routes("")
	if err != nil || len(routes) != 2 {
		t.Fatalf("expected both routes: %v, %v", routes, err)
	}
	cellClient := routes[1].Client
	cell.State = "connecting"
	links.SetProvided([]links.Link{wifi, cell})
	routes, err = router.Routes("")
	if err != nil || len(routes) != 1 || routes[0].Client != wifiClient {
		t.Fatalf("cellular change disturbed Wi-Fi: %v, %v", routes, err)
	}
	cell.State, cell.Generation, cell.ID = "connected", 2, "cell-recovered"
	links.SetProvided([]links.Link{wifi, cell})
	routes, err = router.Routes("")
	if err != nil || len(routes) != 2 || routes[1].Client == cellClient {
		t.Fatalf("recovered carrier reused a stale transport: %v, %v", routes, err)
	}
	s.MultiLink, s.Links = false, []string{"kind:cellular"}
	links.SetProvided([]links.Link{wifi})
	if _, err = router.Routes(""); err != core.ErrNoRoute {
		t.Fatalf("carrier-only fell back to Wi-Fi: %v", err)
	}
}

func TestRequestedCellularRouteWhileAndroidValidationPending(t *testing.T) {
	wifi := links.Link{ID: "wifi", Kind: links.WiFi, Handle: 1, State: "connected", Default: true}
	cell := links.Link{ID: "cell", Kind: links.Cellular, Handle: 2, State: "available"}
	s := core.Settings{MultiLink: true, Links: []string{"kind:wifi", "kind:cellular"}, CellularConsent: true}
	router := New(func() core.Settings { return s })
	defer router.Close()
	for _, phase := range []struct {
		state                  string
		consent, vpn, eligible bool
	}{
		{"available", true, false, false}, {"requested", false, false, false},
		{"requested", true, false, true}, {"connected", true, false, true},
		{"policy-blocked", true, false, false}, {"requested", true, true, false},
	} {
		s.CellularConsent, cell.State = phase.consent, phase.state
		nets := []links.Link{wifi, cell}
		if phase.vpn {
			nets = append(nets, links.Link{ID: "vpn", Kind: links.VPN, Handle: 3, State: "connected", Default: true})
		}
		links.SetProvided(nets)
		routes, _ := router.Routes("")
		found := false
		for _, rt := range routes {
			if rt.ID == cell.ID {
				found = true
			}
		}
		if found != phase.eligible {
			t.Fatalf("phase %+v: cellular present = %t", phase, found)
		}
	}
}
