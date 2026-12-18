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

// newStyleSection picks System, Light or Dark style.
func (a *App) newStyleSection() *gtk.Box {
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
	return vbox(8, &label("Style", "heading").Widget, &row.Widget)
}

func knownScheme(key string) bool {
	for _, c := range colorSchemes {
		if c.key == key {
			return true
		}
	}
	return false
}
