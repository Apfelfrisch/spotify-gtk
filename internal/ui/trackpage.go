package ui

import (
	"fmt"
	"slices"
	"strings"

	"codeberg.org/puregotk/puregotk/v4/gtk"

	"github.com/nils/spotify/internal/spotify"
)

type header struct {
	kind  string // what the page shows, e.g. "Album": a caption over the title
	title string
	sub   string // markup
	cover string
	art   *gtk.Widget // in place of cover, e.g. a mosaic
	extra []*gtk.Widget
	// sortable names the order the tracks come in (e.g. "Recently added")
	// and offers a filter field and a menu to sort them otherwise.
	sortable string
}

type trackPage struct {
	root    *gtk.Widget
	list    *trackListView
	refresh func()
}

func (p trackPage) page() page {
	return page{view: p.root, list: p.list, refresh: p.refresh, cleanup: []func(){p.list.release}}
}

// newTrackPage builds a page with a cover/title header over a track list.
// The header's extra widgets are placed after Play and Shuffle. When all
// tracks come from one album, its column is left out.
func (a *App) newTrackPage(h header, contextURI string, tracks []spotify.Track, showCovers bool) trackPage {
	v := &trackListView{all: tracks, contextURI: contextURI, app: a, showCovers: showCovers, hideAlbum: oneAlbum(tracks)}
	v.build()

	art := h.art
	if art == nil {
		c := newCover(a.tex, 160)
		c.setURL(h.cover)
		art = c.widget()
	}
	info := vbox(4)
	if h.kind != "" {
		appendTo(info, &label(strings.ToUpper(h.kind), "caption-heading", "dim-label").Widget)
	}
	title := label(h.title, "hero-title")
	title.SetTooltipText(h.title)
	appendTo(info, &title.Widget)
	sub := a.artistLabel("dim-label")
	v.onTracksChanged = func() {
		line := escape(trackStats(v.all))
		if h.sub != "" {
			line = h.sub + " · " + line
		}
		sub.label.SetMarkup(line)
		sub.label.SetTooltipMarkup(line)
	}
	v.onTracksChanged()
	appendTo(info, &sub.label.Widget)
	info.SetValign(gtk.AlignEndValue)
	info.SetHexpand(true)
	head := hbox(24, art, &info.Widget)
	head.AddCssClass("page-header")

	play, refresh := a.contextPlayButton(contextURI, v)
	actions := hbox(8,
		&play.Widget,
		&button("Shuffle", "media-playlist-shuffle-symbolic", func() {
			if len(v.tracks) > 0 {
				a.playShuffled(contextURI, v.tracks)
			}
		}, "pill").Widget,
	)
	for _, w := range h.extra {
		appendTo(actions, w)
	}
	if h.sortable != "" && len(tracks) > 0 {
		gap := hbox(0)
		gap.SetHexpand(true)
		appendTo(actions, &gap.Widget)
		appendTo(actions, &filterEntry(v, h.title).Widget)
		appendTo(actions, &sortMenu(v, h.sortable).Widget)
		appendTo(actions, &sortDirection(v).Widget)
	}
	actions.AddCssClass("page-actions")

	root := vbox(0, &head.Widget, &actions.Widget)
	if len(tracks) > 0 {
		appendTo(root, v.columnHeader(h.sortable != ""))
	}
	appendTo(root, v.root)
	return trackPage{root: &root.Widget, list: v, refresh: refresh}
}

func oneAlbum(tracks []spotify.Track) bool {
	return len(tracks) > 0 && !slices.ContainsFunc(tracks, func(t spotify.Track) bool { return t.Album.ID != tracks[0].Album.ID })
}

// contextPlayButton plays contextURI from the list's first track; while
// that context is the one loaded it pauses and resumes instead. render
// shows the player's current state on it.
func (a *App) contextPlayButton(contextURI string, v *trackListView) (b *gtk.Button, render func()) {
	b, content := contentButton("pill", "suggested-action")
	loaded := func() bool { return contextURI != "" && a.contextURI == contextURI && a.track != nil }
	render = func() {
		if contextURI != "" && a.playingContext() == contextURI {
			content.SetLabel("Pause")
			content.SetIconName("media-playback-pause-symbolic")
		} else {
			content.SetLabel("Play")
			content.SetIconName("media-playback-start-symbolic")
		}
	}
	onClicked(b, func() {
		switch {
		case loaded():
			a.playPause()
		case len(v.tracks) > 0:
			a.play(contextURI, v.tracks[0].URI)
		}
	})
	render()
	return b, render
}

func filterEntry(v *trackListView, title string) *gtk.SearchEntry {
	e := gtk.NewSearchEntry()
	e.SetPlaceholderText("Filter " + title)
	e.SetValign(gtk.AlignCenterValue)
	onSearchChanged(e, v.setQuery)
	v.filter = e
	return e
}

// sortMenu picks the list's order; source names the order the tracks come in.
func sortMenu(v *trackListView, source string) *gtk.MenuButton {
	name := func(o trackOrder) string {
		if o == orderSource {
			return source
		}
		return orderNames[o]
	}
	box := vbox(0)
	mb, pop := popoverButton("", "Sort", &box.Widget)
	for o := range orderNames {
		o := trackOrder(o)
		appendTo(box, &menuItem(name(o), func() {
			s := trackSort{order: o}
			if o == v.sort.order {
				s.desc = v.sort.desc
			}
			v.setSort(s)
			pop.Popdown()
		}).Widget)
	}
	mb.AddCssClass("flat")
	mb.SetValign(gtk.AlignCenterValue)
	v.onSortChanged(func() { mb.SetLabel(name(v.sort.order)) })
	return mb
}

// sortDirection reverses the list's order.
func sortDirection(v *trackListView) *gtk.Button {
	b := button("", "view-sort-ascending-symbolic", func() {
		v.setSort(trackSort{order: v.sort.order, desc: !v.sort.desc})
	}, "flat", "circular")
	b.SetValign(gtk.AlignCenterValue)
	v.onSortChanged(func() {
		if v.sort.desc {
			b.SetIconName("view-sort-descending-symbolic")
			b.SetTooltipText("Descending")
		} else {
			b.SetIconName("view-sort-ascending-symbolic")
			b.SetTooltipText("Ascending")
		}
	})
	return b
}

// trackStats is "12 songs · 48 min".
func trackStats(tracks []spotify.Track) string {
	n := "songs"
	if len(tracks) == 1 {
		n = "song"
	}
	return fmt.Sprintf("%d %s · %s", len(tracks), n, fmtTotal(totalMs(tracks)))
}

func totalMs(tracks []spotify.Track) int64 {
	var t int64
	for _, tr := range tracks {
		t += int64(tr.DurationMs)
	}
	return t
}

// fmtTotal renders a running time as "21 h 35 min" or "48 min".
func fmtTotal(ms int64) string {
	m := (max(ms, 0) + 30_000) / 60_000
	if m < 60 {
		return fmt.Sprintf("%d min", m)
	}
	return fmt.Sprintf("%d h %d min", m/60, m%60)
}

// newLikeButton toggles uri (an album or artist) in the user's library.
// saved is the current state; the button says "Like" while the item is not
// in the library and "Dislike" while it is.
func (a *App) newLikeButton(uri string, saved bool) *gtk.Button {
	return newLibraryButton(saved, "Dislike", "Like", func(want bool, done func(ok bool)) {
		a.setSaved(uri, want, done)
	})
}

// newFollowButton follows or unfollows pl; followed is the current state.
func (a *App) newFollowButton(pl spotify.Playlist, followed bool) *gtk.Button {
	return newLibraryButton(followed, "Unfollow", "Follow", func(want bool, done func(ok bool)) {
		a.followPlaylist(pl, want, done)
	})
}

// newLibraryButton toggles an item in the user's library: saved is the
// current state, inLabel and outLabel what the button says while the item is
// in the library or not, and set makes the change, calling done after.
func newLibraryButton(saved bool, inLabel, outLabel string, set func(want bool, done func(ok bool))) *gtk.Button {
	b, content := contentButton("pill")
	render := func() {
		if saved {
			content.SetLabel(inLabel)
			content.SetIconName("sg-heart-filled-symbolic")
		} else {
			content.SetLabel(outLabel)
			content.SetIconName("sg-heart-symbolic")
		}
	}
	onClicked(b, func() {
		want := !saved
		b.SetSensitive(false)
		b.Ref()
		set(want, func(ok bool) {
			defer b.Unref()
			b.SetSensitive(true)
			if ok {
				saved = want
				render()
			}
		})
	})
	render()
	return b
}
