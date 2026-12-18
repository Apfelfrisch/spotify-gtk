package ui

import (
	"testing"
	"time"
)

type fakeTime struct{ t time.Time }

func (f *fakeTime) now() time.Time          { return f.t }
func (f *fakeTime) advance(d time.Duration) { f.t = f.t.Add(d) }

func newTestClock() (*playClock, *fakeTime) {
	f := &fakeTime{}
	return &playClock{now: f.now}, f
}

func assertPos(t *testing.T, c *playClock, ms int64) {
	t.Helper()
	if got := c.position(); got != ms {
		t.Fatalf("position = %d, want %d", got, ms)
	}
}

func TestPlayClockPauseFreezesAndResumeContinues(t *testing.T) {
	c, f := newTestClock()
	c.setRunning(true)

	f.advance(2 * time.Minute)
	assertPos(t, c, 120_000)

	c.setRunning(false)
	f.advance(15 * time.Minute)
	assertPos(t, c, 120_000)

	c.setRunning(true)
	assertPos(t, c, 120_000)
	f.advance(5 * time.Second)
	assertPos(t, c, 125_000)
}

func TestPlayClockSetWhileRunning(t *testing.T) {
	c, f := newTestClock()
	c.setRunning(true)
	f.advance(time.Minute)

	c.set(10_000)
	assertPos(t, c, 10_000)
	f.advance(time.Second)
	assertPos(t, c, 11_000)
}

func TestPlayClockRepeatedPauseIsHarmless(t *testing.T) {
	c, f := newTestClock()
	c.setRunning(true)
	f.advance(30 * time.Second)
	c.setRunning(false)
	f.advance(10 * time.Minute)
	c.setRunning(false)
	assertPos(t, c, 30_000)
}
