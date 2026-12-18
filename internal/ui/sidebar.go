package ui

import (
	"fmt"

	"codeberg.org/puregotk/puregotk/v4/adw"
	"codeberg.org/puregotk/puregotk/v4/gtk"

	"github.com/nils/spotify/internal/spotify"
)

// navigation keys used to highlight the active sidebar entry.
const (
	navHome     = "home"
	navLiked    = "liked"
	navAlbums   = "albums"
	navArtists  = "artists"
	navSetup    = "setup"
	navPlaylist = "playlist:" // + playlist ID
)

type sidebar struct {
	app       *App
	page      *adw.NavigationPage
	title     *adw.WindowTitle
	nav       *gtk.ListBox
	navRows   map[string]*gtk.ListBoxRow
	lists     *gtk.ListBox
	listRows  map[string]playlistRow // by nav key
	playlists []spotify.Playlist

	likedCount *gtk.Label
	likedNow   *gtk.Image
}

type playlistRow struct {
	row *gtk.ListBoxRow
	uri string
	now *gtk.Image
}

type navEntry struct {
	key, text, icon string
	open            func()
}

func newSidebar(a *App) *sidebar {
	s := &sidebar{app: a, navRows: map[string]*gtk.ListBoxRow{}, listRows: map[string]playlistRow{}}

	entries := []navEntry{
		{navHome, "Home", "go-home-symbolic", a.showHome},
		{navLiked, "Liked Songs", "sg-heart-symbolic", a.showLiked},
		{navAlbums, "Albums", "media-optical-cd-audio-symbolic", a.showAlbums},
		{navArtists, "Artists", "avatar-default-symbolic", a.showArtists},
	}
	s.nav = gtk.NewListBox()
	s.nav.AddCssClass("navigation-sidebar")
	for _, e := range entries {
		icon := gtk.NewImageFromIconName(e.icon)
		text := label(e.text)
		text.SetHexpand(true)
		row := hbox(12, &icon.Widget, &text.Widget)
		if e.key == navLiked {
			s.likedCount = label("", "dim-label", "caption", "numeric")
			s.likedNow = nowPlayingIcon()
			appendTo(row, &s.likedCount.Widget)
			appendTo(row, &s.likedNow.Widget)
		}
		s.navRows[e.key] = addRow(s.nav, &row.Widget)
	}
	onRowActivated(s.nav, func(i int) {
		if i < len(entries) {
			entries[i].open()
		}
	})

	s.lists = gtk.NewListBox()
	s.lists.AddCssClass("navigation-sidebar")
	s.lists.AddCssClass("sidebar-playlists")
	onRowActivated(s.lists, func(i int) {
		if i < len(s.playlists) {
			a.showPlaylist(s.playlists[i])
		}
	})

	heading := label("Playlists", "heading", "dim-label", "sidebar-heading")
	box := vbox(0, &s.nav.Widget, &heading.Widget, &s.lists.Widget)

	s.title = adw.NewWindowTitle("spotify-go", "")
	header := adw.NewHeaderBar()
	header.SetTitleWidget(&s.title.Widget)
	s.title.Unref()
	menu := a.newMainMenu()
	header.PackEnd(&menu.Widget)
	menu.Unref()
	tv := adw.NewToolbarView()
	tv.AddTopBar(&header.Widget)
	header.Unref()
	sw := scrolled(&box.Widget)
	tv.SetContent(&sw.Widget)
	sw.Unref()
	s.page = adw.NewNavigationPage(&tv.Widget, "spotify-go")
	tv.Unref()
	return s
}

// nowPlayingIcon marks the sidebar entry whose context plays.
func nowPlayingIcon() *gtk.Image {
	img := gtk.NewImageFromIconName("audio-volume-high-symbolic")
	img.AddCssClass("accent")
	img.SetTooltipText("Playing")
	img.SetVisible(false)
	return img
}

func (s *sidebar) setUser(name string) {
	s.title.SetSubtitle(name)
	s.refreshPlaying()
}

func (s *sidebar) setLikedCount(n int) {
	s.likedCount.SetText(fmt.Sprint(n))
	s.likedCount.SetTooltipText(fmt.Sprintf("%d songs", n))
}

func (s *sidebar) setPlaylists(pls []spotify.Playlist) {
	s.playlists = pls
	s.lists.RemoveAll()
	s.listRows = map[string]playlistRow{}
	for _, pl := range pls {
		art := newCover(s.app.tex, 32)
		// Spotify's smallest playlist picture is 60px.
		art.setURL(spotify.SmallestImage(pl.Images, 60))
		name := label(pl.Name)
		name.SetTooltipText(pl.Name)
		name.SetHexpand(true)
		now := nowPlayingIcon()
		box := hbox(10, art.widget(), &name.Widget, &now.Widget)
		s.listRows[navPlaylist+pl.ID] = playlistRow{row: addRow(s.lists, &box.Widget), uri: pl.URI, now: now}
	}
	if c := s.app.current; c != nil {
		s.setActive(c.nav)
	}
	s.refreshPlaying()
}

// refreshPlaying marks the entry whose context plays.
func (s *sidebar) refreshPlaying() {
	playing := s.app.playingContext()
	s.likedNow.SetVisible(playing != "" && playing == s.app.likedURI())
	for _, r := range s.listRows {
		r.now.SetVisible(r.uri == playing)
	}
}

// setActive highlights the entry for key ("" clears the highlight).
func (s *sidebar) setActive(key string) {
	if row, ok := s.navRows[key]; ok {
		s.lists.UnselectAll()
		s.nav.SelectRow(row)
		return
	}
	s.nav.UnselectAll()
	if r, ok := s.listRows[key]; ok {
		s.lists.SelectRow(r.row)
	} else {
		s.lists.UnselectAll()
	}
}
