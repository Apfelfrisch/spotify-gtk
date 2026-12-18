package ui

import "codeberg.org/puregotk/puregotk/v4/gtk"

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
