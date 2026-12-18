package ui

import (
	"codeberg.org/puregotk/puregotk/v4/adw"
	"codeberg.org/puregotk/puregotk/v4/gtk"
)

var colorSchemes = []struct {
	key, label string
	scheme     adw.ColorScheme
}{
	{"system", "System", adw.ColorSchemeDefaultValue},
	{"light", "Light", adw.ColorSchemeForceLightValue},
	{"dark", "Dark", adw.ColorSchemeForceDarkValue},
}

// applyColorScheme sets the style from the config; "system" (or anything
// unknown) follows the desktop's light/dark preference.
func (a *App) applyColorScheme() {
	scheme := adw.ColorSchemeDefaultValue
	for _, c := range colorSchemes {
		if a.cfg != nil && c.key == a.cfg.ColorScheme {
			scheme = c.scheme
		}
	}
	adw.StyleManagerGetDefault().SetColorScheme(scheme)
}

func (a *App) setColorScheme(key string) {
	if a.cfg.ColorScheme == key {
		return
	}
	a.cfg.ColorScheme = key
	a.applyColorScheme()
	if err := a.cfg.Save(); err != nil {
		a.log.Warn("save config", "error", err)
	}
}

// newStyleMenu is a header bar menu to pick System, Light or Dark style.
func (a *App) newStyleMenu() *gtk.MenuButton {
	row := hbox(0)
	row.AddCssClass("linked")
	var first *gtk.ToggleButton
	for _, c := range colorSchemes {
		b := gtk.NewToggleButtonWithLabel(c.label)
		b.SetHexpand(true)
		if first == nil {
			first = b
		} else {
			b.SetGroup(first)
		}
		b.SetActive(c.key == a.cfg.ColorScheme || (c.key == "system" && !knownScheme(a.cfg.ColorScheme)))
		onActivated(b, func() { a.setColorScheme(c.key) })
		appendTo(row, &b.Widget)
	}
	box := vbox(8, &label("Style", "heading").Widget, &row.Widget)
	box.SetMarginTop(6)
	box.SetMarginBottom(6)
	box.SetMarginStart(6)
	box.SetMarginEnd(6)

	pop := gtk.NewPopover()
	pop.SetChild(&box.Widget)
	box.Unref()
	mb := gtk.NewMenuButton()
	mb.SetIconName("open-menu-symbolic")
	mb.SetTooltipText("Main Menu")
	mb.SetPopover(pop)
	pop.Unref()
	return mb
}

func knownScheme(key string) bool {
	for _, c := range colorSchemes {
		if c.key == key {
			return true
		}
	}
	return false
}
