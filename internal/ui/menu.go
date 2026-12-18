package ui

import (
	"codeberg.org/puregotk/puregotk/v4/gtk"

	"github.com/nils/spotify/internal/spotify"
)

// newMainMenu is the sidebar's header bar menu: style and one-time setup.
func (a *App) newMainMenu() *gtk.MenuButton {
	setup := menuItem("Web API Setup…", nil)
	sep := gtk.NewSeparator(gtk.OrientationHorizontalValue)
	box := vbox(6, &a.newStyleSection().Widget, &sep.Widget, &setup.Widget)
	box.AddCssClass("main-menu")

	mb, pop := popoverButton("open-menu-symbolic", "Main Menu", &box.Widget)
	onClicked(setup, func() {
		pop.Popdown()
		a.showSetup()
	})
	return mb
}

// trackMenu is the content of a track's menu: remove it (if set) and add it
// to one of the user's playlists. dismiss closes the menu.
func (a *App) trackMenu(t spotify.Track, remove *trackAction, dismiss func()) *gtk.Box {
	box := vbox(0)
	box.AddCssClass("track-menu")
	if remove != nil {
		appendTo(box, &menuItem(remove.label, func() {
			dismiss()
			remove.do(t)
		}).Widget)
		appendTo(box, &gtk.NewSeparator(gtk.OrientationHorizontalValue).Widget)
	}
	appendTo(box, &label("Add to Playlist", "caption-heading", "dim-label", "menu-heading").Widget)

	pls := a.editablePlaylists()
	if len(pls) == 0 {
		appendTo(box, &label("You have no playlists to add to.", "dim-label", "menu-heading").Widget)
		return box
	}
	items := vbox(0)
	for _, pl := range pls {
		appendTo(items, &menuItem(pl.Name, func() {
			dismiss()
			a.addToPlaylist(pl, t)
		}).Widget)
	}
	sw := gtk.NewScrolledWindow()
	sw.SetPolicy(gtk.PolicyNeverValue, gtk.PolicyAutomaticValue)
	sw.SetPropagateNaturalHeight(true)
	sw.SetPropagateNaturalWidth(true)
	sw.SetMaxContentHeight(320)
	sw.SetChild(&items.Widget)
	items.Unref()
	appendTo(box, &sw.Widget)
	return box
}
