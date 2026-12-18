package ui

import (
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
	page      *adw.NavigationPage
	title     *adw.WindowTitle
	nav       *gtk.ListBox
	navRows   map[string]*gtk.ListBoxRow
	lists     *gtk.ListBox
	listRows  map[string]*gtk.ListBoxRow
	playlists []spotify.Playlist
}

type navEntry struct {
	key, text, icon string
	open            func()
}

func newSidebar(a *App) *sidebar {
	s := &sidebar{navRows: map[string]*gtk.ListBoxRow{}, listRows: map[string]*gtk.ListBoxRow{}}

	entries := []navEntry{
		{navHome, "Home", "go-home-symbolic", a.showHome},
		{navLiked, "Liked Songs", "sg-heart-symbolic", a.showLiked},
		{navAlbums, "Albums", "media-optical-cd-audio-symbolic", a.showAlbums},
		{navArtists, "Artists", "avatar-default-symbolic", a.showArtists},
		{navSetup, "Web API Setup", "emblem-system-symbolic", a.showSetup},
	}
	s.nav = gtk.NewListBox()
	s.nav.AddCssClass("navigation-sidebar")
	for _, e := range entries {
		icon := gtk.NewImageFromIconName(e.icon)
		s.navRows[e.key] = s.addRow(s.nav, &hbox(12, &icon.Widget, &label(e.text).Widget).Widget)
	}
	onRowActivated(s.nav, func(i int) {
		if i < len(entries) {
			entries[i].open()
		}
	})

	s.lists = gtk.NewListBox()
	s.lists.AddCssClass("navigation-sidebar")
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
	menu := a.newStyleMenu()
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

func (s *sidebar) addRow(lb *gtk.ListBox, child *gtk.Widget) *gtk.ListBoxRow {
	row := gtk.NewListBoxRow()
	row.SetChild(child)
	child.Unref()
	lb.Append(&row.Widget)
	row.Unref()
	return row
}

func (s *sidebar) setUser(name string) { s.title.SetSubtitle(name) }

func (s *sidebar) setPlaylists(pls []spotify.Playlist) {
	s.playlists = pls
	s.lists.RemoveAll()
	s.listRows = map[string]*gtk.ListBoxRow{}
	for _, pl := range pls {
		l := label(pl.Name)
		l.SetTooltipText(pl.Name)
		s.listRows[navPlaylist+pl.ID] = s.addRow(s.lists, &l.Widget)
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
	if row, ok := s.listRows[key]; ok {
		s.lists.SelectRow(row)
	} else {
		s.lists.UnselectAll()
	}
}
