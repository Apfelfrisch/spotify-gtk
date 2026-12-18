package ui

import (
	"context"
	"errors"
	"fmt"
	"math/rand"

	"github.com/nils/spotify/internal/backend"
	"github.com/nils/spotify/internal/spotify"
)

// The player bar drives the device that plays: the embedded player, or
// another device of the account (a.remote). The embedded player's events
// describe only itself, so they are ignored while another device plays and
// its state is read afresh once playback comes back.

type controls interface {
	Play(ctx context.Context, uri, skipTo string) error
	Resume(ctx context.Context) error
	Pause(ctx context.Context) error
	Next(ctx context.Context) error
	Prev(ctx context.Context) error
	Seek(ctx context.Context, ms int64) error
	SetVolume(ctx context.Context, v float64) error
}

func (a *App) controls() controls {
	if a.remote != nil {
		return a.be.Remote(a.remote.ID)
	}
	return a.be
}

// ---------------------------------------------------------------------------
// state (main thread only)

func (a *App) eventLoop() {
	events, cancel := a.be.Events()
	defer cancel()
	for {
		select {
		case <-a.ctx.Done():
			return
		case ev, ok := <-events:
			if !ok {
				return
			}
			runOnMain(func() { a.handleEvent(ev) })
		}
	}
}

func (a *App) handleEvent(ev backend.Event) {
	switch ev.Kind {
	case backend.EvDevices:
		a.setDevices(ev.Devices)
	case backend.EvActive, backend.EvInactive:
		a.refreshDevices()
	}
	if a.remote == nil {
		a.applyLocalEvent(ev)
	}
}

func (a *App) applyLocalEvent(ev backend.Event) {
	switch ev.Kind {
	case backend.EvMetadata:
		a.setTrack(ev.Track)
		a.queuePanel.advanceTo(ev.Track.URI)
	case backend.EvWillPlay:
		a.setContext(ev.Context)
	case backend.EvPlaying:
		a.setContext(ev.Context)
		a.setPlaying(true)
	case backend.EvPaused:
		a.setContext(ev.Context)
		a.setPlaying(false)
	case backend.EvNotPlaying:
		a.clock.setRunning(false)
	case backend.EvStopped:
		a.setContext("")
		a.setPlaying(false)
		a.setTrack(nil)
	case backend.EvSeek:
		a.clock.set(int64(ev.Position))
		a.bar.setPosition(int64(ev.Position), int64(ev.Duration))
	case backend.EvVolume:
		a.showVolume(percent(ev.Volume, ev.VolumeMax))
	case backend.EvShuffle:
		a.bar.setShuffle(ev.Flag)
	case backend.EvRepeatContext:
		a.bar.setRepeat(ev.Flag, a.bar.repeatTrack)
	case backend.EvRepeatTrack:
		a.bar.setRepeat(a.bar.repeatCtx, ev.Flag)
	case backend.EvInactive:
		// Another device took over, or Spotify idled this one while paused.
		a.setPlaying(false)
	}
}

func (a *App) applyStatus(st *backend.Status) {
	a.setContext(st.Context)
	a.showTrack(st.Track)
	a.setPlaying(!st.Paused && !st.Stopped)
	a.showVolume(percent(st.Volume, st.VolumeSteps))
	a.bar.setShuffle(st.Shuffle)
	a.bar.setRepeat(st.RepeatContext, st.RepeatTrack)
}

func (a *App) syncLocal() {
	a.async(func() (func(), error) {
		st, err := a.be.Status(a.ctx)
		if err != nil {
			return nil, err
		}
		return func() {
			if a.remote == nil {
				a.applyStatus(st)
			}
		}, nil
	})
}

func (a *App) refreshDevices() {
	go func() {
		devs, err := a.be.Devices(a.ctx)
		if err != nil {
			if !errors.Is(err, context.Canceled) {
				a.log.Warn("connect devices", "error", err)
			}
			return
		}
		runOnMain(func() { a.setDevices(devs) })
	}()
}

func (a *App) setDevices(devs *backend.Devices) {
	a.bar.devices.update(devs)
	wasRemote := a.remote != nil
	a.remote = nil
	if r := devs.Remote(); r != nil {
		dev := *r
		a.remote = &dev
	}
	a.bar.updateSensitivity()
	switch {
	case a.remote != nil:
		a.showVolume(a.remote.Volume * 100)
		if np := devs.NowPlaying; np != nil {
			a.setContext(np.Context)
			a.showTrack(np.Track())
			a.setPlaying(np.Playing)
		} else {
			a.setContext("")
			a.showTrack(nil)
			a.setPlaying(false)
		}
	case wasRemote:
		a.syncLocal()
	}
}

// showTrack is setTrack that only moves the position while the track stays.
func (a *App) showTrack(t *backend.Track) {
	switch {
	case t == nil && a.track == nil:
	case t == nil || t.URI != a.currentURI():
		a.setTrack(t)
	default:
		a.track = t
		a.clock.set(t.Position)
		a.bar.setPosition(t.Position, int64(t.Duration))
	}
}

func (a *App) setTrack(t *backend.Track) {
	a.track = t
	if t != nil {
		a.clock.set(t.Position)
	}
	a.bar.setTrack(t)
	a.refreshViews()
}

func (a *App) setPlaying(on bool) {
	a.clock.setRunning(on)
	if on != a.bar.playing {
		a.bar.setPlaying(on)
		a.refreshViews()
	}
}

// setContext records the album, playlist, ... that plays (by URI). Events
// without one leave it as it is.
func (a *App) setContext(uri string) {
	if uri == a.contextURI {
		return
	}
	a.contextURI = uri
	a.refreshViews()
}

// playingContext is the URI of the context that is playing right now, ""
// while paused or stopped.
func (a *App) playingContext() string {
	if !a.bar.playing {
		return ""
	}
	return a.contextURI
}

func (a *App) showVolume(pct float64) {
	a.volume = pct
	a.bar.setVolume(pct)
	a.bar.devices.setVolume(pct)
}

func percent(v, max uint32) float64 {
	if max == 0 {
		return 0
	}
	return float64(v) * 100 / float64(max)
}

// refreshViews redraws what shows player or library state: the open page
// and its track list, the queue and the sidebar.
func (a *App) refreshViews() {
	if a.currentList != nil {
		a.currentList.refresh()
	}
	if a.current != nil && a.current.refresh != nil {
		a.current.refresh()
	}
	a.queuePanel.refreshRows()
	a.side.refreshPlaying()
}

func (a *App) currentURI() string {
	if a.track == nil {
		return ""
	}
	return a.track.URI
}

func (a *App) tick() bool {
	if a.clock.running && a.track != nil {
		a.bar.setPosition(a.clock.position(), int64(a.track.Duration))
	}
	return a.ctx.Err() == nil
}

// ---------------------------------------------------------------------------
// commands (main thread → background)

// play starts contextURI at trackURI; if the context fails, the track alone.
// Loading a context drops librespot's queue.
func (a *App) play(contextURI, trackURI string) {
	a.queuePanel.clear()
	c := a.controls()
	a.do("play", func(ctx context.Context) error {
		if contextURI == "" {
			return c.Play(ctx, trackURI, "")
		}
		if err := c.Play(ctx, contextURI, trackURI); err != nil {
			a.log.Warn("context play failed, playing track alone", "context", contextURI, "error", err)
			if trackURI == "" {
				return err
			}
			return c.Play(ctx, trackURI, "")
		}
		return nil
	})
}

// queue appends t to the play queue without touching what is playing.
// librespot needs a loaded context to queue into, so with nothing loaded the
// track is played instead. Another device's queue cannot be reached.
func (a *App) queue(t spotify.Track) {
	if a.remote != nil {
		a.toast(fmt.Sprintf("The queue only works while playing on this computer, not on %s", a.remote.Name))
		return
	}
	if a.track == nil {
		a.play("", t.URI)
		return
	}
	a.do("queue", func(ctx context.Context) error {
		if err := a.be.AddToQueue(ctx, t.URI); err != nil {
			return err
		}
		runOnMain(func() {
			a.queuePanel.add(t)
			a.toast(fmt.Sprintf("Added “%s” to queue", t.Name))
		})
		return nil
	})
}

// playShuffled starts contextURI at a random track. Shuffle can only be
// switched on here; another device just starts at the random track.
func (a *App) playShuffled(contextURI string, tracks []spotify.Track) {
	a.queuePanel.clear()
	start := tracks[rand.Intn(len(tracks))].URI
	if a.remote != nil {
		a.play(contextURI, start)
		return
	}
	a.do("shuffle", func(ctx context.Context) error {
		if err := a.be.SetShuffle(ctx, true); err != nil {
			return err
		}
		return a.be.Play(ctx, contextURI, start)
	})
}

func (a *App) playPause() {
	if a.track == nil {
		return
	}
	c := a.controls()
	if a.bar.playing {
		a.do("pause", c.Pause)
	} else {
		a.do("resume", c.Resume)
	}
}

func (a *App) next() { a.do("next", a.controls().Next) }
func (a *App) prev() { a.do("prev", a.controls().Prev) }

func (a *App) seek(ms int64) {
	a.clock.set(ms)
	c := a.controls()
	a.do("seek", func(ctx context.Context) error { return c.Seek(ctx, ms) })
}

func (a *App) setVolumePercent(pct float64) {
	a.showVolume(pct)
	c := a.controls()
	a.do("volume", func(ctx context.Context) error { return c.SetVolume(ctx, pct/100) })
}

func (a *App) toggleMute() {
	if a.volume > 0 {
		a.lastVolume = a.volume
		a.setVolumePercent(0)
		return
	}
	pct := a.lastVolume
	if pct == 0 {
		pct = 50
	}
	a.setVolumePercent(pct)
}

func (a *App) toggleShuffle() {
	on := !a.bar.shuffle
	a.do("shuffle", func(ctx context.Context) error { return a.be.SetShuffle(ctx, on) })
}

// cycleRepeat: off → context → track → off.
func (a *App) cycleRepeat() {
	ctxOn, trackOn := a.bar.repeatCtx, a.bar.repeatTrack
	var nc, nt bool
	switch {
	case !ctxOn && !trackOn:
		nc, nt = true, false
	case ctxOn && !trackOn:
		nc, nt = true, true
	default:
		nc, nt = false, false
	}
	a.do("repeat", func(ctx context.Context) error {
		if err := a.be.SetRepeatContext(ctx, nc); err != nil {
			return err
		}
		return a.be.SetRepeatTrack(ctx, nt)
	})
}
