package ui

import (
	"sync"
	"time"

	"codeberg.org/puregotk/puregotk/v4/adw"
	"codeberg.org/puregotk/puregotk/v4/glib"
	"codeberg.org/puregotk/puregotk/v4/gtk"
	"codeberg.org/puregotk/puregotk/v4/pango"
)

// puregotk turns every distinct Go func passed to a Connect* call into a
// native trampoline, and there can only ever be 2000 of them. So each signal
// is connected through one package-level dispatcher that looks up the
// handler of the emitting instance in handlers. Handlers are dropped when
// their widget is destroyed. Only touched on the GTK main thread.
var handlers = map[uintptr]any{}

var destroyed = func(w gtk.Widget) { delete(handlers, w.Ptr) }

// register stores h for w and reports whether w had no handler before, in
// which case the caller connects the signal (once per widget).
func register(w *gtk.Widget, h any) bool {
	_, had := handlers[w.Ptr]
	handlers[w.Ptr] = h
	if !had {
		w.ConnectDestroy(&destroyed)
	}
	return !had
}

func handler[T any](ptr uintptr) (T, bool) {
	h, ok := handlers[ptr].(T)
	return h, ok
}

var (
	buttonClicked = func(b gtk.Button) {
		if f, ok := handler[func()](b.Ptr); ok {
			f()
		}
	}
	linkActivated = func(l gtk.Label, uri string) bool {
		if f, ok := handler[func(string)](l.Ptr); ok {
			f(uri)
			return true
		}
		return false
	}
	listActivated = func(l gtk.ListView, pos uint32) {
		if f, ok := handler[func(int)](l.Ptr); ok {
			f(int(pos))
		}
	}
	gridActivated = func(g gtk.GridView, pos uint32) {
		if f, ok := handler[func(int)](g.Ptr); ok {
			f(int(pos))
		}
	}
	listBoxActivated = func(l gtk.ListBox, row uintptr) {
		if f, ok := handler[func(int)](l.Ptr); ok {
			r := gtk.ListBoxRow{}
			r.Ptr = row
			f(int(r.GetIndex()))
		}
	}
	flowBoxActivated = func(fb gtk.FlowBox, child uintptr) {
		if f, ok := handler[func(int)](fb.Ptr); ok {
			c := gtk.FlowBoxChild{}
			c.Ptr = child
			f(int(c.GetIndex()))
		}
	}
	rangeChanged = func(r gtk.Range, _ gtk.ScrollType, v float64) bool {
		if f, ok := handler[func(float64)](r.Ptr); ok {
			f(v)
		}
		return false
	}
	toggled = func(b gtk.ToggleButton) {
		if f, ok := handler[func()](b.Ptr); ok && b.GetActive() {
			f()
		}
	}
	searchActivated = func(e gtk.SearchEntry) {
		if f, ok := handler[func(string)](e.Ptr); ok {
			f(e.GetText())
		}
	}
	searchChanged = func(e gtk.SearchEntry) {
		if f, ok := handler[func(string)](e.Ptr); ok {
			f(e.GetText())
		}
	}
	widgetShown = func(w gtk.Widget) {
		if f, ok := handler[func()](w.Ptr); ok {
			f()
		}
	}
	entryActivated = func(e gtk.Entry) {
		if f, ok := handler[func(string)](e.Ptr); ok {
			f(e.GetText())
		}
	}
	itemSetup = func(f gtk.SignalListItemFactory, item uintptr) {
		if h, ok := handler[*factory](f.Ptr); ok {
			it := &gtk.ListItem{}
			it.Ptr = item
			h.setup(it)
		}
	}
	itemBind = func(f gtk.SignalListItemFactory, item uintptr) {
		if h, ok := handler[*factory](f.Ptr); ok {
			it := &gtk.ListItem{}
			it.Ptr = item
			h.bind(it)
		}
	}
	itemUnbind = func(f gtk.SignalListItemFactory, item uintptr) {
		if h, ok := handler[*factory](f.Ptr); ok && h.unbind != nil {
			it := &gtk.ListItem{}
			it.Ptr = item
			h.unbind(it)
		}
	}
)

func onClicked(b *gtk.Button, f func()) {
	if register(&b.Widget, f) {
		b.ConnectClicked(&buttonClicked)
	}
}

// onActivated runs f when b becomes active (not when it is deactivated).
func onActivated(b *gtk.ToggleButton, f func()) {
	if register(&b.Widget, f) {
		b.ConnectToggled(&toggled)
	}
}

// onLink handles clicks on <a href> links in l's markup.
func onLink(l *gtk.Label, f func(uri string)) {
	if register(&l.Widget, f) {
		l.ConnectActivateLink(&linkActivated)
	}
}

func onListActivate(l *gtk.ListView, f func(pos int)) {
	if register(&l.Widget, f) {
		l.ConnectActivate(&listActivated)
	}
}

func onGridActivate(g *gtk.GridView, f func(pos int)) {
	if register(&g.Widget, f) {
		g.ConnectActivate(&gridActivated)
	}
}

func onRowActivated(l *gtk.ListBox, f func(idx int)) {
	if register(&l.Widget, f) {
		l.ConnectRowActivated(&listBoxActivated)
	}
}

func onChildActivated(fb *gtk.FlowBox, f func(idx int)) {
	if register(&fb.Widget, f) {
		fb.ConnectChildActivated(&flowBoxActivated)
	}
}

// onUserChange reports values the user picks on r (not SetValue calls).
func onUserChange(s *gtk.Scale, f func(v float64)) {
	if register(&s.Widget, f) {
		s.ConnectChangeValue(&rangeChanged)
	}
}

func onShow(w *gtk.Widget, f func()) {
	if register(w, f) {
		w.ConnectShow(&widgetShown)
	}
}

func onSearch(e *gtk.SearchEntry, f func(text string)) {
	if register(&e.Widget, f) {
		e.ConnectActivate(&searchActivated)
	}
}

// onSearchChanged reports e's text as the user types (debounced by GTK).
func onSearchChanged(e *gtk.SearchEntry, f func(text string)) {
	if register(&e.Widget, f) {
		e.ConnectSearchChanged(&searchChanged)
	}
}

func onEntryActivate(e *gtk.Entry, f func(text string)) {
	if register(&e.Widget, f) {
		e.ConnectActivate(&entryActivated)
	}
}

// factory builds list rows: setup creates a row widget for a ListItem,
// bind fills it for the item's position, unbind (optional) releases it.
type factory struct {
	f      *gtk.SignalListItemFactory
	setup  func(*gtk.ListItem)
	bind   func(*gtk.ListItem)
	unbind func(*gtk.ListItem)
}

func newFactory(setup, bind, unbind func(*gtk.ListItem)) *factory {
	h := &factory{f: gtk.NewSignalListItemFactory(), setup: setup, bind: bind, unbind: unbind}
	handlers[h.f.Ptr] = h
	h.f.ConnectSetup(&itemSetup)
	h.f.ConnectBind(&itemBind)
	h.f.ConnectUnbind(&itemUnbind)
	return h
}

// release forgets the handlers once the view is gone; the view owned the
// factory itself (list and grid views take over the reference).
func (h *factory) release() { delete(handlers, h.f.Ptr) }

// ---------------------------------------------------------------------------
// main loop

var (
	mainMu   sync.Mutex
	mainSeq  uintptr
	mainFns  = map[uintptr]func() bool{}
	mainCall = glib.SourceFunc(func(id uintptr) bool {
		mainMu.Lock()
		f := mainFns[id]
		mainMu.Unlock()
		again := f != nil && f()
		if !again {
			mainMu.Lock()
			delete(mainFns, id)
			mainMu.Unlock()
		}
		return again
	})
)

func addSource(f func() bool) uintptr {
	mainMu.Lock()
	mainSeq++
	id := mainSeq
	mainFns[id] = f
	mainMu.Unlock()
	return id
}

// runOnMain runs f on the GTK main thread; safe from any goroutine.
func runOnMain(f func()) {
	glib.IdleAdd(&mainCall, addSource(func() bool { f(); return false }))
}

// every calls f on the main thread every d until f returns false.
func every(d time.Duration, f func() bool) {
	glib.TimeoutAdd(uint32(d.Milliseconds()), &mainCall, addSource(f))
}

// debouncer runs the last function given to it once d has passed without a
// newer one. Main thread only.
type debouncer struct {
	d   time.Duration
	gen int
}

func (db *debouncer) run(f func()) {
	db.gen++
	gen := db.gen
	glib.TimeoutAdd(uint32(db.d.Milliseconds()), &mainCall, addSource(func() bool {
		if gen == db.gen {
			f()
		}
		return false
	}))
}

// ---------------------------------------------------------------------------
// widget helpers. Constructors hand back a reference the caller owns; the
// helpers that put children into containers drop it, so the container is
// the only owner and destroying it frees the children.

func vbox(spacing int, children ...*gtk.Widget) *gtk.Box {
	return fill(gtk.NewBox(gtk.OrientationVerticalValue, int32(spacing)), children)
}

func hbox(spacing int, children ...*gtk.Widget) *gtk.Box {
	return fill(gtk.NewBox(gtk.OrientationHorizontalValue, int32(spacing)), children)
}

func fill(b *gtk.Box, children []*gtk.Widget) *gtk.Box {
	for _, c := range children {
		appendTo(b, c)
	}
	return b
}

func appendTo(b *gtk.Box, c *gtk.Widget) {
	if c == nil {
		return
	}
	b.Append(c)
	c.Unref()
}

func label(text string, classes ...string) *gtk.Label {
	l := gtk.NewLabel(text)
	l.SetXalign(0)
	l.SetEllipsize(pango.EllipsizeEndValue)
	for _, c := range classes {
		l.AddCssClass(c)
	}
	return l
}

// wrapLabel is a multi-line label that wraps instead of ellipsising.
func wrapLabel(text string, classes ...string) *gtk.Label {
	l := label(text, classes...)
	l.SetEllipsize(pango.EllipsizeNoneValue)
	l.SetWrap(true)
	l.SetWrapMode(pango.WrapWordCharValue)
	return l
}

func button(text, icon string, f func(), classes ...string) *gtk.Button {
	var b *gtk.Button
	switch {
	case text == "":
		b = gtk.NewButtonFromIconName(icon)
	case icon == "":
		b = gtk.NewButtonWithLabel(text)
	default:
		var bc *adw.ButtonContent
		b, bc = contentButton()
		bc.SetLabel(text)
		bc.SetIconName(icon)
	}
	for _, c := range classes {
		b.AddCssClass(c)
	}
	if f != nil {
		onClicked(b, f)
	}
	return b
}

// contentButton is a button showing an icon and a label, which the caller
// sets and may change later through the returned content.
func contentButton(classes ...string) (*gtk.Button, *adw.ButtonContent) {
	b := gtk.NewButton()
	bc := adw.NewButtonContent()
	b.SetChild(&bc.Widget)
	bc.Unref()
	for _, c := range classes {
		b.AddCssClass(c)
	}
	return b, bc
}

// menuItem is a flat button with a left-aligned label, for popover menus.
func menuItem(text string, f func()) *gtk.Button {
	b := gtk.NewButton()
	l := label(text)
	b.SetChild(&l.Widget)
	l.Unref()
	b.AddCssClass("flat")
	if f != nil {
		onClicked(b, f)
	}
	return b
}

func addRow(lb *gtk.ListBox, child *gtk.Widget) *gtk.ListBoxRow {
	row := gtk.NewListBoxRow()
	row.SetChild(child)
	child.Unref()
	lb.Append(&row.Widget)
	row.Unref()
	return row
}

// popoverButton opens a popover holding child; the button owns the popover.
func popoverButton(icon, tooltip string, child *gtk.Widget) (*gtk.MenuButton, *gtk.Popover) {
	pop := gtk.NewPopover()
	pop.SetChild(child)
	child.Unref()
	mb := gtk.NewMenuButton()
	mb.SetIconName(icon)
	mb.SetTooltipText(tooltip)
	mb.SetPopover(pop)
	pop.Unref()
	return mb, pop
}

func scrolled(child *gtk.Widget) *gtk.ScrolledWindow {
	sw := gtk.NewScrolledWindow()
	sw.SetPolicy(gtk.PolicyNeverValue, gtk.PolicyAutomaticValue)
	sw.SetVexpand(true)
	sw.SetHexpand(true)
	sw.SetChild(child)
	child.Unref()
	return sw
}

func spinner(size int) *gtk.Spinner {
	s := gtk.NewSpinner()
	s.SetSizeRequest(int32(size), int32(size))
	s.Start()
	return s
}

func escape(s string) string { return glib.MarkupEscapeText(s, -1) }
