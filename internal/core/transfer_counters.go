package core

import "sync/atomic"

// Engine-lifetime payload written, independent of runner, range and route
// lifetimes. Re-downloaded bytes count as traffic, existing partials do not.
type transferCounters struct {
	wifi, cellular, other, completed atomic.Int64
}

func (c *transferCounters) record(kind string, n int64) {
	switch kind {
	case "wifi":
		c.wifi.Add(n)
	case "cellular":
		c.cellular.Add(n)
	default:
		c.other.Add(n)
	}
}

func (m *Manager) TransferCounters() [4]int64 {
	c := &m.transfers
	return [4]int64{c.wifi.Load(), c.cellular.Load(), c.other.Load(), c.completed.Load()}
}
