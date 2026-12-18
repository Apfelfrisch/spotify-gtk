package ui

import "time"

// playClock extrapolates the playback position between player events, which
// report it only on track changes and seeks.
type playClock struct {
	base    int64
	at      time.Time
	running bool
	now     func() time.Time
}

func (c *playClock) set(ms int64) {
	c.base = ms
	c.at = c.now()
}

func (c *playClock) position() int64 {
	if !c.running {
		return c.base
	}
	return c.base + c.now().Sub(c.at).Milliseconds()
}

func (c *playClock) setRunning(on bool) {
	c.set(c.position())
	c.running = on
}
