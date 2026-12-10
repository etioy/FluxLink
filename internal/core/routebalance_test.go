package core

import (
	"testing"
	"time"
)

func TestFullRoutesCanReduceCellularWithoutTakingWiFiSlots(t *testing.T) {
	for _, tc := range []struct {
		name      string
		sampleMiB int64
		keep      bool
	}{
		{"keep higher combined throughput", 48, true},
		{"restore when fewer slots slow the transfer", 24, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wifi, cell := &routeState{}, &routeState{}
			routes := []*routeState{wifi, cell}
			wifi.conns.Store(16)
			cell.conns.Store(16)
			b := routeBalance{direction: -1}
			now := time.Now()
			b.observe(now, routes, 16, false, 0, 1<<30)
			wifi.bytes.Store(28 << 20)
			cell.bytes.Store(8 << 20)
			now = now.Add(balanceWindow)
			b.observe(now, routes, 16, false, 36<<20, 1<<30)
			if b.trial == nil || !b.holdsWorkerCount() || b.trial.desired().workers != [2]int32{16, 12} {
				t.Fatal("expected a trial that leaves Wi-Fi at 16")
			}
			for count := int32(15); count >= 12; count-- {
				if !cell.yield.CompareAndSwap(true, false) || wifi.yield.Load() {
					t.Fatal("only a cellular worker should yield")
				}
				cell.conns.Store(count)
				b.observe(now, routes, 16, false, 36<<20, 1<<30)
			}
			if b.preferred() != nil {
				t.Fatal("trial should leave vacated slots unused")
			}
			now = now.Add(balanceSettle)
			b.observe(now, routes, 16, false, 36<<20, 1<<30)
			now = now.Add(balanceWindow)
			b.observe(now, routes, 16, false, (36+tc.sampleMiB)<<20, 1<<30)
			if tc.keep {
				if b.trial != nil || !b.holdsWorkerCount() || b.accepted.workers != [2]int32{16, 12} {
					t.Fatal("expected faster split to stay active")
				}
				b.observe(now, routes[:1], 16, false, 84<<20, 1<<30)
				if b.holdsWorkerCount() {
					t.Fatal("a route change must clear the trial limit")
				}
			} else {
				if b.preferred() != cell || wifi.yield.Load() {
					t.Fatal("expected cellular to reclaim its slots while Wi-Fi stays active")
				}
				cell.conns.Store(16)
				b.observe(now, routes, 16, false, 60<<20, 1<<30)
				if b.trial != nil || b.holdsWorkerCount() {
					t.Fatal("rollback did not release the trial limit")
				}
			}
		})
	}
}

func TestDaytimeImbalanceMovesMultipleSlotsWithoutIdlingEitherRoute(t *testing.T) {
	wifi, cell := &routeState{}, &routeState{}
	wifi.conns.Store(8)
	cell.conns.Store(8)
	routes := []*routeState{wifi, cell}
	b := routeBalance{direction: -1}
	now := time.Now()
	var written int64
	observe := func(elapsed time.Duration) {
		now = now.Add(elapsed)
		b.observe(now, routes, 16, true, written, 1<<30)
	}
	observe(0)
	wifi.bytes.Store(24 << 20)
	cell.bytes.Store(6 << 20)
	written = 30 << 20
	observe(balanceWindow)
	if b.trial == nil || b.trial.desired().workers != [2]int32{12, 4} {
		t.Fatal("saturated 8/8 split did not trial 12/4")
	}
	for i := 0; i < 4; i++ {
		if !cell.yield.CompareAndSwap(true, false) || b.preferred() != wifi {
			t.Fatal("expected a cellular slot to move to Wi-Fi")
		}
		observe(0)
		if cell.yield.Load() {
			t.Fatal("a second worker was asked to yield before the first exited")
		}
		cell.conns.Add(-1)
		wifi.conns.Add(1)
		observe(0)
	}
	observe(balanceSettle)
	written += 39 << 20
	observe(balanceWindow)
	if b.trial != nil || b.accepted.workers != [2]int32{12, 4} || cell.yield.Load() {
		t.Fatal("faster combined split was not retained")
	}
}

func TestFirstTrialFavorsMeasuredCapacity(t *testing.T) {
	for _, faster := range []int{0, 1} {
		routes := []*routeState{{}, {}}
		routes[faster].conns.Store(10)
		routes[1-faster].conns.Store(6)
		b := routeBalance{direction: -1}
		now := time.Now()
		b.observe(now, routes, 16, true, 0, 1<<30)
		routes[faster].bytes.Add(48 << 20)
		routes[1-faster].bytes.Add(12 << 20)
		b.observe(now.Add(balanceWindow), routes, 16, true, 60<<20, 1<<30)
		if b.preferred() != routes[faster] || !routes[1-faster].yield.Load() {
			t.Fatal("first trial did not favor the route delivering more per worker")
		}
	}
}

func TestSlowWorkerDoesNotClaimHalfOfFastRange(t *testing.T) {
	wifi, cell := &routeState{Route: Route{ID: "wifi"}}, &routeState{Route: Route{ID: "cell"}}
	wifi.sample.speed, cell.sample.speed = 8<<20, 2<<20
	wifi.conns.Store(2)
	cell.conns.Store(2)
	s := routeSet{list: []*routeState{wifi, cell}}
	if s.tailShare("wifi", cell) != 0.2 || s.tailShare("cell", wifi) != 0.8 {
		t.Fatal("tail split must reflect measured capacity in both directions")
	}
}

func TestLateRouteCanReachBalanceTrialFloor(t *testing.T) {
	wifi, cell := &routeState{}, &routeState{}
	s := routeSet{list: []*routeState{wifi, cell}}
	wifi.conns.Store(15)
	cell.conns.Store(1)
	if s.offerSlot(cell, 1) {
		t.Fatal("offered a slot beyond the configured route limit")
	}
	if s.pick(16) != cell || !s.offerSlot(cell, 16) || !wifi.yield.Load() {
		t.Fatal("late route stranded with one worker at saturation")
	}
	wifi.conns.Store(14)
	cell.conns.Store(2)
	if s.offerSlot(cell, 16) {
		t.Fatal("continued forcing reallocations after reaching the sampling floor")
	}
}

func TestConnectionSplitTrialUsesCombinedThroughput(t *testing.T) {
	const fileSize = 1 << 30
	const baseline = 6 << 20
	for _, tc := range []struct {
		name string
		rate int64
		keep bool
	}{
		{"keep when total improves", 7 << 20, true},
		{"restore when total falls", 5 << 20, false},
		{"restore when gain is within noise", baseline + 64<<10, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wifi, cell := &routeState{}, &routeState{}
			wifi.conns.Store(22)
			cell.conns.Store(10)
			routes := []*routeState{wifi, cell}
			b := routeBalance{direction: -1}
			now := time.Now()
			var written int64
			observe := func(d time.Duration, bytes int64) {
				now = now.Add(d)
				written += bytes
				b.observe(now, routes, 32, true, written, fileSize-written)
			}

			observe(0, 0)
			observe(balanceWindow, baseline*6)
			if !wifi.yield.Load() || b.preferred() != cell {
				t.Fatal("expected one Wi-Fi slot to be offered to cellular")
			}
			wifi.conns.Store(21)
			cell.conns.Store(11)
			observe(0, 0)
			observe(balanceSettle, 0)
			observe(balanceWindow, tc.rate*6)

			if tc.keep {
				if b.trial != nil || cell.yield.Load() {
					t.Fatal("a faster allocation should be retained")
				}
				cell.conns.Add(-1)
				if b.preferred() != cell {
					t.Fatal("the accepted split should guide replacement workers")
				}
				return
			}
			if !cell.yield.Load() || b.preferred() != wifi {
				t.Fatal("expected a return to the original split")
			}
			cell.conns.Store(10)
			wifi.conns.Store(22)
			observe(0, 0)
			if b.trial != nil || cell.yield.Load() || wifi.yield.Load() {
				t.Fatal("the restore should complete without leaving a pending yield")
			}
		})
	}
}

func TestConnectionSplitTrialAbandonsWithdrawnRoute(t *testing.T) {
	wifi, cell := &routeState{}, &routeState{}
	wifi.conns.Store(22)
	cell.conns.Store(10)
	b := routeBalance{direction: -1}
	now := time.Now()
	b.observe(now, []*routeState{wifi, cell}, 32, true, 0, 1<<30)
	b.observe(now.Add(balanceWindow), []*routeState{wifi, cell}, 32, true, 32<<20, 1<<30)
	if b.trial == nil {
		t.Fatal("expected an active trial")
	}
	cell.dead.Store(true)
	b.observe(now.Add(balanceWindow), []*routeState{wifi}, 32, true, 32<<20, 1<<30)
	if b.trial != nil || wifi.yield.Load() || b.preferred() != nil {
		t.Fatal("trial survived the removal of its cellular route")
	}
}
