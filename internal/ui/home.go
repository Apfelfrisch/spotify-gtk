package ui

import (
	"context"
	"slices"
	"strings"
	"time"

	"codeberg.org/puregotk/puregotk/v4/gtk"

	"github.com/nils/spotify/internal/spotify"
)

// shelfSize is how many cards a Home section shows before "Show all".
const shelfSize = 8

// quickPlaylists is how many playlists the quick-access tiles offer next to
// Liked Songs.
const quickPlaylists = 5

func (a *App) showHome() {
	a.showAsync("Home", navHome, func(ctx context.Context) (func() page, error) {
		recent, err := a.api.RecentlyPlayed(ctx, 50)
		if err != nil {
			a.log.Warn("recently played", "error", err)
		}
		pls, err := a.api.MyPlaylists(ctx, maxPlaylists)
		if err != nil {
			a.log.Warn("playlists", "error", err)
		}
		return func() page { return a.homePage(a.recentCards(recent), pls) }, nil
	})
}

func (a *App) homePage(recent []cardData, pls []spotify.Playlist) page {
	greeting := greetingFor(time.Now())
	if a.user != nil && a.user.DisplayName != "" {
		greeting += ", " + a.user.DisplayName
	}
	box := vbox(12, &label(greeting, "title-1").Widget, a.quickTiles(pls))
	box.AddCssClass("page")
	a.addShelf(box, "Recently played", recent)
	a.addShelf(box, "Your playlists", a.playlistCards(pls))
	return page{view: &scrolled(&box.Widget).Widget}
}

func greetingFor(t time.Time) string {
	switch h := t.Hour(); {
	case h >= 5 && h < 12:
		return "Good morning"
	case h >= 12 && h < 18:
		return "Good afternoon"
	default:
		return "Good evening"
	}
}

// recentCards turns the play history into one card per album, newest first.
// Editions of an album (remaster, deluxe) share its artwork and count as
// one. A card plays its album from the track that was played.
func (a *App) recentCards(history []spotify.PlayHistory) []cardData {
	seen := map[string]bool{}
	var cards []cardData
	for _, h := range history {
		t := h.Track
		img := spotify.SmallestImage(t.Album.Images, 300)
		keys := []string{t.Album.URI, img, editionKey(t)}
		if t.URI == "" || slices.ContainsFunc(keys, func(k string) bool { return k != "" && seen[k] }) {
			continue
		}
		for _, k := range keys {
			seen[k] = true
		}
		cards = append(cards, cardData{
			title: t.Name, artists: t.Artists, img: img,
			onTap: func() { a.play(t.Album.URI, t.URI) },
		})
	}
	return cards
}

// addShelf appends a titled row of cards; with more cards than fit, its
// "Show all" opens them in a grid of their own.
func (a *App) addShelf(box *gtk.Box, title string, cards []cardData) {
	if len(cards) == 0 {
		return
	}
	var showAll func()
	if len(cards) > shelfSize {
		showAll = func() { a.showCards(title, cards) }
	}
	appendTo(box, &sectionHeader(title, showAll).Widget)
	appendTo(box, a.newCardFlow(cards[:min(len(cards), shelfSize)]))
}

// editionKey names t's album by artist and title without an edition suffix
// such as " (Remastered)" or " - Deluxe", so that editions match.
func editionKey(t spotify.Track) string {
	name := strings.ToLower(t.Album.Name)
	for _, sep := range []string{" (", " [", " - "} {
		if i := strings.Index(name, sep); i > 0 {
			name = name[:i]
		}
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return ""
	}
	return strings.ToLower(firstArtist(t)) + "|" + name
}

func sectionHeader(title string, showAll func()) *gtk.Box {
	t := label(title, "title-3")
	t.SetHexpand(true)
	box := hbox(12, &t.Widget)
	if showAll != nil {
		appendTo(box, &button("Show all", "", showAll, "flat", "show-all").Widget)
	}
	box.AddCssClass("section-title")
	return box
}

// showCards opens cards in a grid page.
func (a *App) showCards(title string, cards []cardData) {
	p := a.newGrid(cards)
	e := a.show(title, "", p.view)
	e.cleanup = p.cleanup
}

// quickTiles are compact shortcuts to Liked Songs and the first playlists.
func (a *App) quickTiles(pls []spotify.Playlist) *gtk.Widget {
	type tile struct {
		art  *gtk.Widget
		name string
		open func()
	}
	tiles := []tile{{a.likedArt(a.latestLiked, 56), "Liked Songs", a.showLiked}}
	for _, pl := range pls[:min(len(pls), quickPlaylists)] {
		c := newCover(a.tex, 56)
		c.setURL(spotify.SmallestImage(pl.Images, 128))
		tiles = append(tiles, tile{c.widget(), pl.Name, func() { a.showPlaylist(pl) }})
	}

	fb := gtk.NewFlowBox()
	fb.SetSelectionMode(gtk.SelectionNoneValue)
	fb.SetActivateOnSingleClick(true)
	fb.SetHomogeneous(true)
	fb.SetMinChildrenPerLine(2)
	fb.SetMaxChildrenPerLine(3)
	fb.SetColumnSpacing(8)
	fb.SetRowSpacing(8)
	fb.AddCssClass("quick-tiles")
	for _, t := range tiles {
		name := label(t.name, "heading")
		name.SetTooltipText(t.name)
		name.SetHexpand(true)
		row := hbox(12, t.art, &name.Widget)
		row.SetOverflow(gtk.OverflowHiddenValue)
		row.AddCssClass("quick-tile")
		fb.Append(&row.Widget)
		row.Unref()
	}
	onChildActivated(fb, func(i int) {
		if i < len(tiles) {
			tiles[i].open()
		}
	})
	return &fb.Widget
}
