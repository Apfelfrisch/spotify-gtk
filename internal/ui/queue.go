package ui

import (
	"context"
	"slices"

	"codeberg.org/puregotk/puregotk/v4/adw"
	"codeberg.org/puregotk/puregotk/v4/gobject"
	"codeberg.org/puregotk/puregotk/v4/gtk"

	"github.com/nils/spotify/internal/spotify"
)

// queuePanel slides the play queue in over the right side of the page,
// leaving the page underneath where it was. It mirrors librespot's play
// queue, which librespot does not expose: the tracks added here that have
// not started playing yet. The list is only built while the panel is open.
type queuePanel struct {
	app    *App
	view   *adw.OverlaySplitView
	body   *adw.Bin
	list   *trackListView
	tracks []spotify.Track
}

// newQueuePanel wraps content; toggle stays pressed exactly while the panel
// is open, whichever side opens or closes it.
func newQueuePanel(a *App, content *gtk.Widget, toggle *gtk.ToggleButton) *queuePanel {
	p := &queuePanel{app: a, body: adw.NewBin()}

	heading := label("Queue", "title-3", "sidebar-heading")
	p.body.SetVexpand(true)
	panel := vbox(0, &heading.Widget, &p.body.Widget)

	p.view = adw.NewOverlaySplitView()
	p.view.SetCollapsed(true)
	p.view.SetShowSidebar(false)
	p.view.SetSidebarPosition(gtk.PackEndValue)
	p.view.SetMinSidebarWidth(320)
	p.view.SetMaxSidebarWidth(420)
	p.view.SetSidebarWidthFraction(0.35)
	p.view.SetSidebar(&panel.Widget)
	panel.Unref()
	p.view.SetContent(content)

	toggle.BindProperty("active", &p.view.Object, "show-sidebar",
		gobject.GBindingBidirectionalValue|gobject.GBindingSyncCreateValue)
	onActivated(toggle, p.render)
	return p
}

func (p *queuePanel) add(t spotify.Track) {
	p.tracks = append(p.tracks, t)
	p.changed()
}

// advanceTo drops queued tracks up to and including uri once it plays; the
// ones before it were skipped.
func (p *queuePanel) advanceTo(uri string) {
	if i := slices.IndexFunc(p.tracks, func(t spotify.Track) bool { return t.URI == uri }); i >= 0 {
		p.tracks = p.tracks[i+1:]
		p.changed()
	}
}

// remove takes the first queued entry of t out of the player's queue and
// then out of the panel.
func (p *queuePanel) remove(t spotify.Track) {
	a := p.app
	a.do("remove from queue", func(ctx context.Context) error {
		if err := a.be.RemoveFromQueue(ctx, t.URI); err != nil {
			return err
		}
		runOnMain(func() {
			if i := slices.IndexFunc(p.tracks, func(q spotify.Track) bool { return q.URI == t.URI }); i >= 0 {
				p.tracks = slices.Delete(p.tracks, i, i+1)
				p.changed()
			}
		})
		return nil
	})
}

func (p *queuePanel) clear() {
	if len(p.tracks) > 0 {
		p.tracks = nil
		p.changed()
	}
}

// refreshRows updates the shown rows in place, e.g. after a like toggle.
func (p *queuePanel) refreshRows() {
	if p.list != nil && p.view.GetShowSidebar() {
		p.list.refresh()
	}
}

func (p *queuePanel) changed() {
	if p.view.GetShowSidebar() {
		p.render()
	}
}

func (p *queuePanel) render() {
	if p.list != nil {
		p.list.release()
		p.list = nil
	}
	if len(p.tracks) == 0 {
		v := messageView("Your queue is empty. Add songs with the + button on a track.")
		p.body.SetChild(v)
		v.Unref()
		return
	}
	a := p.app
	tracks := slices.Clone(p.tracks)
	p.list = a.newTrackList("", tracks, true)
	p.list.hideAlbum, p.list.hideQueueAction = true, true
	p.list.remove = &trackAction{label: "Remove from Queue", do: p.remove}
	p.list.onActivate = func(pos int) {
		uri := tracks[pos].URI
		a.do("skip", func(ctx context.Context) error { return a.be.SkipTo(ctx, uri) })
	}
	p.body.SetChild(p.list.root)
	p.list.root.Unref()
}
