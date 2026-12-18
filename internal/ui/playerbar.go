package ui

import (
	"strings"
	"time"

	"codeberg.org/puregotk/puregotk/v4/gtk"

	"github.com/nils/spotify/internal/backend"
	"github.com/nils/spotify/internal/spotify"
)

// playerBar is the bottom "now playing" strip.
type playerBar struct {
	root *gtk.Widget
	app  *App

	cover  *cover
	title  *gtk.Label
	artist *artistLine
	like   *gtk.Button

	shuffleBtn *gtk.Button
	prevBtn    *gtk.Button
	playBtn    *gtk.Button
	nextBtn    *gtk.Button
	repeatBtn  *gtk.Button

	elapsed   *gtk.Label
	total     *gtk.Label
	progress  *gtk.Scale
	duration  int64
	dragging  bool
	seekLater debouncer

	queueBtn *gtk.ToggleButton
	devices  *devicePanel
	volIcon  *gtk.Button
	volume   *gtk.Scale

	playing     bool
	shuffle     bool
	repeatCtx   bool
	repeatTrack bool
}

func newPlayerBar(a *App) *playerBar {
	b := &playerBar{app: a, seekLater: debouncer{d: 250 * time.Millisecond}}

	b.cover = newCover(a.tex, 56)
	b.title = label("Nothing playing", "heading")
	b.artist = a.artistLabel("dim-label", "caption")
	b.like = button("", "sg-heart-symbolic", func() {
		uri := a.currentURI()
		saved, known := a.api.SavedCached(uri)
		if uri == "" || !known {
			return
		}
		b.like.SetSensitive(false)
		a.setSaved(uri, !saved)
	}, "flat", "circular", "like", "always")
	b.like.SetValign(gtk.AlignCenterValue)
	b.like.SetVisible(false)
	text := vbox(2, &b.title.Widget, &b.artist.label.Widget)
	text.SetValign(gtk.AlignCenterValue)
	text.SetHexpand(true)
	b.title.SetMaxWidthChars(1)
	b.artist.label.SetMaxWidthChars(1)
	left := hbox(12, b.cover.widget(), &text.Widget, &b.like.Widget)
	left.SetSizeRequest(300, -1)

	b.shuffleBtn = button("", "media-playlist-shuffle-symbolic", a.toggleShuffle, "flat", "circular")
	b.shuffleBtn.SetTooltipText("Shuffle")
	b.playBtn = button("", "media-playback-start-symbolic", a.playPause, "circular", "suggested-action", "play-button")
	b.playBtn.SetTooltipText("Play")
	b.repeatBtn = button("", "media-playlist-repeat-symbolic", a.cycleRepeat, "flat", "circular")
	b.repeatBtn.SetTooltipText("Repeat")
	b.prevBtn = button("", "media-skip-backward-symbolic", a.prev, "flat", "circular")
	b.prevBtn.SetTooltipText("Previous")
	b.nextBtn = button("", "media-skip-forward-symbolic", a.next, "flat", "circular")
	b.nextBtn.SetTooltipText("Next")
	controls := hbox(8, &b.shuffleBtn.Widget, &b.prevBtn.Widget, &b.playBtn.Widget, &b.nextBtn.Widget, &b.repeatBtn.Widget)
	controls.SetHalign(gtk.AlignCenterValue)

	b.elapsed = label("0:00", "dim-label", "caption", "numeric")
	b.elapsed.SetXalign(1)
	b.elapsed.SetWidthChars(6)
	b.total = label("0:00", "dim-label", "caption", "numeric")
	b.total.SetWidthChars(6)
	b.progress = gtk.NewScaleWithRange(gtk.OrientationHorizontalValue, 0, 1, 1000)
	b.progress.SetDrawValue(false)
	b.progress.SetHexpand(true)
	onUserChange(b.progress, func(v float64) {
		b.dragging = true
		b.elapsed.SetText(fmtDuration(int64(v)))
		b.seekLater.run(func() {
			b.dragging = false
			a.seek(int64(v))
		})
	})
	progress := hbox(6, &b.elapsed.Widget, &b.progress.Widget, &b.total.Widget)
	center := vbox(0, &controls.Widget, &progress.Widget)
	center.SetSizeRequest(520, -1)
	center.SetValign(gtk.AlignCenterValue)

	b.volIcon = button("", "audio-volume-high-symbolic", a.toggleMute, "flat", "circular")
	b.volIcon.SetTooltipText("Mute")
	b.volume = newVolumeScale(a)
	b.volume.SetSizeRequest(160, -1)
	b.volume.SetValue(100)
	b.queueBtn = gtk.NewToggleButton()
	b.queueBtn.SetIconName("view-list-bullet-symbolic")
	b.queueBtn.AddCssClass("flat")
	b.queueBtn.AddCssClass("circular")
	b.queueBtn.SetTooltipText("Queue")
	b.devices = newDevicePanel(a)
	right := hbox(4, &b.queueBtn.Widget, &b.devices.button.Widget, &b.volIcon.Widget, &b.volume.Widget)
	right.SetValign(gtk.AlignCenterValue)

	cb := gtk.NewCenterBox()
	cb.SetStartWidget(&left.Widget)
	left.Unref()
	cb.SetCenterWidget(&center.Widget)
	center.Unref()
	cb.SetEndWidget(&right.Widget)
	right.Unref()
	cb.AddCssClass("player-bar")
	root := vbox(0, &cb.Widget, &b.devices.strip.Widget)
	b.root = &root.Widget
	b.setTrack(nil)
	return b
}

func (b *playerBar) setTrack(t *backend.Track) {
	b.updateSensitivity()
	if t == nil {
		b.title.SetText("Nothing playing")
		b.title.SetTooltipText("")
		b.artist.setText("Pick a song, album or playlist")
		b.cover.setURL("")
		b.like.SetVisible(false)
		b.progress.SetValue(0)
		b.elapsed.SetText("–:––")
		b.total.SetText("–:––")
		return
	}
	b.title.SetText(t.Name)
	b.title.SetTooltipText(t.Name)
	b.artist.setText(strings.Join(t.Artists, ", "))
	b.cover.setURL(t.CoverURL)
	b.setPosition(t.Position, int64(t.Duration))
	b.refreshLike()
	b.resolve(t.URI, t.CoverURL == "")
}

// refreshLike shows the playing track's library state from the client cache.
func (b *playerBar) refreshLike() {
	uri := b.app.currentURI()
	saved, known := b.app.api.SavedCached(uri)
	b.like.SetVisible(uri != "" && known)
	setLikeIcon(b.like, saved, known)
}

// resolve fetches from the Web API what the player does not report about
// the playing track: its artist IDs, which turn the artist names into links,
// whether it is in the library, and, if needCover (another device reports
// none), its cover.
func (b *playerBar) resolve(uri string, needCover bool) {
	a := b.app
	id, ok := strings.CutPrefix(uri, "spotify:track:")
	if !ok || !a.webAPIReady() {
		return
	}
	a.async(func() (func(), error) {
		t, err := a.api.Track(a.ctx, id)
		if err != nil {
			a.log.Debug("resolve playing track", "error", err)
		}
		if _, serr := a.api.Saved(a.ctx, []string{uri}); serr != nil {
			a.log.Debug("library lookup", "uri", uri, "error", serr)
		}
		return func() {
			if a.currentURI() != uri {
				return
			}
			if t != nil {
				b.artist.set("", t.Artists, "")
				if needCover {
					b.cover.setURL(spotify.SmallestImage(t.Album.Images, 300))
				}
			}
			b.refreshLike()
		}, nil
	})
}

func (b *playerBar) setPlaying(playing bool) {
	b.playing = playing
	if playing {
		b.playBtn.SetIconName("media-playback-pause-symbolic")
		b.playBtn.SetTooltipText("Pause")
	} else {
		b.playBtn.SetIconName("media-playback-start-symbolic")
		b.playBtn.SetTooltipText("Play")
	}
}

func (b *playerBar) setPosition(pos, dur int64) {
	if b.dragging || b.app.track == nil {
		return
	}
	if dur <= 0 {
		dur = 1
	}
	if dur != b.duration {
		b.duration = dur
		b.progress.SetRange(0, float64(dur))
	}
	if pos > dur {
		pos = dur
	}
	b.progress.SetValue(float64(pos))
	b.elapsed.SetText(fmtDuration(pos))
	if dur > 1 {
		b.total.SetText(fmtDuration(dur))
	} else {
		b.total.SetText("0:00")
	}
}

func (b *playerBar) setVolume(pct float64) {
	b.volume.SetValue(pct)
	if pct == 0 {
		b.volIcon.SetIconName("audio-volume-muted-symbolic")
		b.volIcon.SetTooltipText("Unmute")
	} else {
		b.volIcon.SetIconName("audio-volume-high-symbolic")
		b.volIcon.SetTooltipText("Mute")
	}
}

// newVolumeScale is a 0..100 slider for the volume of the device that plays.
func newVolumeScale(a *App) *gtk.Scale {
	s := gtk.NewScaleWithRange(gtk.OrientationHorizontalValue, 0, 100, 1)
	s.SetDrawValue(false)
	later := &debouncer{d: 150 * time.Millisecond}
	onUserChange(s, func(v float64) {
		later.run(func() { a.setVolumePercent(v) })
	})
	return s
}

func setToggled(w *gtk.Widget, on bool) {
	if on {
		w.AddCssClass("toggled")
	} else {
		w.RemoveCssClass("toggled")
	}
}

// updateSensitivity greys out what cannot act: everything while nothing is
// loaded, shuffle and repeat while another device plays (it takes no such
// commands).
func (b *playerBar) updateSensitivity() {
	loaded := b.app.track != nil
	for _, w := range []*gtk.Widget{&b.prevBtn.Widget, &b.playBtn.Widget, &b.nextBtn.Widget, &b.progress.Widget} {
		w.SetSensitive(loaded)
	}
	b.shuffleBtn.SetSensitive(loaded && b.app.remote == nil)
	b.repeatBtn.SetSensitive(loaded && b.app.remote == nil)
}

func (b *playerBar) setShuffle(on bool) {
	b.shuffle = on
	setToggled(&b.shuffleBtn.Widget, on)
}

func (b *playerBar) setRepeat(ctx, track bool) {
	b.repeatCtx, b.repeatTrack = ctx, track
	if track {
		b.repeatBtn.SetIconName("media-playlist-repeat-song-symbolic")
	} else {
		b.repeatBtn.SetIconName("media-playlist-repeat-symbolic")
	}
	setToggled(&b.repeatBtn.Widget, ctx || track)
}
