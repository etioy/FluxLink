package core

import "time"

const (
	balanceWindow   = 6 * time.Second
	balanceSettle   = 2 * time.Second
	balanceMoveWait = 4 * time.Second
	balanceCooldown = 8 * time.Second
)

type workerSplit struct {
	routes  [2]*routeState
	workers [2]int32
}

type trialStage uint8

const (
	moving trialStage = iota
	settling
	measuring
	restoring
)

type splitTrial struct {
	original  workerSplit
	target    int
	slots     int32
	reduce    bool
	baseRate  float64
	stage     trialStage
	since     time.Time
	bytes     int64
	lastYield [2]int32
}

// routeBalance tests changes to the split against aggregate committed bytes
// while leaving connection caps intact.
type routeBalance struct {
	stable     workerSplit
	routeBytes [2]int64
	accepted   workerSplit
	since      time.Time
	bytes      int64
	next       time.Time
	direction  int
	trial      *splitTrial
	reduced    bool
}

func (b *routeBalance) preferred() *routeState {
	t := b.trial
	split := b.accepted
	if t != nil {
		split = t.desired()
	}
	for i, rt := range split.routes {
		if rt != nil && !rt.dead.Load() && rt.conns.Load() < split.workers[i] {
			return rt
		}
	}
	return nil
}

func (t *splitTrial) desired() workerSplit {
	split := t.original
	if t.stage != restoring {
		if !t.reduce {
			split.workers[t.target] += t.slots
		}
		split.workers[1-t.target] -= t.slots
	}
	return split
}

// A reduction trial must let slots stay empty, including after it wins.
func (b *routeBalance) holdsWorkerCount() bool {
	return b.reduced || (b.trial != nil && b.trial.reduce)
}

func (b *routeBalance) observe(now time.Time, live []*routeState, limit int, saturated bool, written, remaining int64) {
	var split workerSplit
	if len(live) == len(split.routes) {
		for i, rt := range live {
			split.routes[i], split.workers[i] = rt, rt.conns.Load()
		}
	}
	if split.routes != b.accepted.routes {
		b.accepted = workerSplit{}
		b.reduced = false
	}
	if b.trial != nil {
		b.advance(now, split, written, remaining)
		return
	}
	full := split.workers[0] == int32(limit) && split.workers[1] == int32(limit)
	if b.reduced || (!saturated && !full) || len(live) != len(split.routes) || split.workers[0] < 2 || split.workers[1] < 2 ||
		remaining < 64<<20 || now.Before(b.next) {
		b.since = time.Time{}
		return
	}
	if b.since.IsZero() || b.stable != split {
		b.stable, b.since, b.bytes = split, now, written
		for i, rt := range split.routes {
			b.routeBytes[i] = rt.bytes.Load()
		}
		return
	}
	if now.Sub(b.since) < balanceWindow {
		return
	}
	rate := float64(written-b.bytes) / now.Sub(b.since).Seconds()
	b.since = time.Time{}
	if rate <= 0 || float64(remaining)/rate < (2*balanceWindow+balanceSettle).Seconds() {
		return
	}
	target := b.direction
	var perWorker [2]float64
	for i, route := range split.routes {
		perWorker[i] = float64(route.bytes.Load()-b.routeBytes[i]) / float64(split.workers[i])
	}
	if target < 0 {
		target = 0
		if split.workers[1] < split.workers[0] {
			target = 1
		}
		// Compare delivered bytes per worker over the same stable window.
		// This chooses a trial direction; aggregate throughput still decides
		// whether the new allocation is retained.
		if perWorker[0] > perWorker[1] {
			target = 0
		} else if perWorker[1] > perWorker[0] {
			target = 1
		}
	}
	if !full && (split.workers[target] >= int32(limit) || split.workers[1-target] <= 2) {
		target = 1 - target
	}
	if split.workers[1-target] <= 2 || (!full && split.workers[target] >= int32(limit)) ||
		!split.routes[1-target].yield.CompareAndSwap(false, true) {
		return
	}
	slots := int32(1)
	donor := 1 - target
	// One slot at a time takes several measurement windows to help a
	// starved route. A clear imbalance warrants a larger, reversible trial.
	if perWorker[target] > 0 && perWorker[target] >= 2*perWorker[donor] {
		slots = min(4, max(1, split.workers[donor]/2), split.workers[donor]-2)
		if !full {
			slots = min(slots, int32(limit)-split.workers[target])
		}
	}
	b.trial = &splitTrial{original: split, target: target, slots: slots, reduce: full, baseRate: rate, since: now}
	b.trial.lastYield[donor] = split.workers[donor]
}

func (b *routeBalance) advance(now time.Time, split workerSplit, written, remaining int64) {
	t := b.trial
	if split.routes != t.original.routes || remaining < 64<<20 {
		b.finish(now, false)
		return
	}
	want := t.desired().workers
	switch t.stage {
	case moving, restoring:
		if split.workers == want {
			t.original.routes[0].yield.Store(false)
			t.original.routes[1].yield.Store(false)
			if t.stage == restoring {
				b.accepted = split
				b.finish(now, false)
			} else {
				t.stage, t.since = settling, now
			}
		} else if now.Sub(t.since) >= balanceMoveWait {
			if t.stage == restoring {
				b.finish(now, false)
			} else {
				t.stage, t.since = restoring, now
				for _, route := range split.routes {
					route.yield.Store(false)
				}
			}
		} else {
			for i, route := range split.routes {
				if split.workers[i] <= want[i] {
					route.yield.Store(false)
				} else if split.workers[i] != t.lastYield[i] {
					route.yield.Store(true)
					t.lastYield[i] = split.workers[i]
				}
			}
		}
	case settling, measuring:
		if split.workers != want {
			b.finish(now, false)
			return
		}
		if t.stage == settling && now.Sub(t.since) >= balanceSettle {
			t.stage, t.since, t.bytes = measuring, now, written
		} else if t.stage == measuring && now.Sub(t.since) >= balanceWindow {
			rate := float64(written-t.bytes) / now.Sub(t.since).Seconds()
			if rate > 1.05*t.baseRate {
				b.accepted = split
				b.reduced = t.reduce
				b.finish(now, true)
			} else {
				t.stage, t.since = restoring, now
				if !t.reduce {
					t.original.routes[t.target].yield.Store(true)
					t.lastYield[t.target] = split.workers[t.target]
				}
			}
		}
	}
}

func (b *routeBalance) finish(now time.Time, keep bool) {
	t := b.trial
	for _, route := range t.original.routes {
		route.yield.Store(false)
	}
	b.direction = t.target
	if !keep {
		b.direction = 1 - b.direction
	}
	b.trial, b.next, b.since = nil, now.Add(balanceCooldown), time.Time{}
}
