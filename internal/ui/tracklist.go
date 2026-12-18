package ui

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"

	"codeberg.org/puregotk/puregotk/v4/gtk"

	"github.com/nils/spotify/internal/spotify"
)

// trackOrder sorts a track list; orderSource keeps the order the tracks
// came in (album order, playlist order, most recently liked first).
type trackOrder int

const (
	orderSource trackOrder = iota
	orderTitle
	orderArtist
	orderAlbum
	orderDuration
)

// orderNames are the orders' menu labels; orderSource's is the caller's.
var orderNames = [...]string{
	orderSource:   "",
	orderTitle:    "Title",
	orderArtist:   "Artist",
	orderAlbum:    "Album",
	orderDuration: "Duration",
}

// trackSort is a list's order and whether it is reversed.
type trackSort struct {
	order trackOrder
	desc  bool
}

// cycle is the sort after clicking o's column: o ascending, then o
// descending, then back to the source order.
func (s trackSort) cycle(o trackOrder) trackSort {
	switch {
	case s.order != o:
		return trackSort{order: o}
	case !s.desc:
		return trackSort{order: o, desc: true}
	}
	return trackSort{}
}

// sortTracks orders tracks in place; ties keep their source order.
func (s trackSort) sortTracks(tracks []spotify.Track) {
	c := compareTracks(s.order)
	switch {
	case c == nil && s.desc:
		slices.Reverse(tracks)
	case c == nil:
	case s.desc:
		slices.SortStableFunc(tracks, func(a, b spotify.Track) int { return c(b, a) })
	default:
		slices.SortStableFunc(tracks, c)
	}
}

func compareTracks(order trackOrder) func(a, b spotify.Track) int {
	fold := strings.ToLower
	switch order {
	case orderTitle:
		return func(a, b spotify.Track) int { return cmp.Compare(fold(a.Name), fold(b.Name)) }
	case orderArtist:
		return func(a, b spotify.Track) int { return cmp.Compare(fold(firstArtist(a)), fold(firstArtist(b))) }
	case orderAlbum:
		return func(a, b spotify.Track) int { return cmp.Compare(fold(a.Album.Name), fold(b.Album.Name)) }
	case orderDuration:
		return func(a, b spotify.Track) int { return cmp.Compare(a.DurationMs, b.DurationMs) }
	}
	return nil
}

func firstArtist(t spotify.Track) string {
	if len(t.Artists) == 0 {
		return ""
	}
	return t.Artists[0].Name
}

// matches reports whether t's title, artists or album contain q (lower case).
func matches(t spotify.Track, q string) bool {
	if strings.Contains(strings.ToLower(t.Name), q) || strings.Contains(strings.ToLower(t.Album.Name), q) {
		return true
	}
	return slices.ContainsFunc(t.Artists, func(ar spotify.Artist) bool {
		return strings.Contains(strings.ToLower(ar.Name), q)
	})
}

type trackListView struct {
	app        *App
	root       *gtk.Widget
	list       *gtk.ListView
	model      *gtk.StringList
	fac        *factory
	contextURI string
	showCovers bool
	// all holds every loaded track in source order; tracks is what the
	// list shows of them, after query and order.
	all    []spotify.Track
	tracks []spotify.Track
	query  string
	filter *gtk.SearchEntry // that sets query, if any
	sort   trackSort
	// sortChanged are run whenever sort changes.
	sortChanged []func()
	// Set before the list is shown to drop columns from its rows.
	hideAlbum       bool
	hideQueueAction bool
	rows            map[uintptr]*trackRow // by ListItem
	bound           map[*trackRow]int
	more            *gtk.Spinner
	// onNearEnd, if set, is called when one of the last rows is shown
	// (used for endless lists that fetch more).
	onNearEnd func()
	// onActivate, if set, replaces playing the clicked track in contextURI.
	onActivate func(pos int)
	// remove, if set, offers to take a row's track out of where the list
	// got it from (a playlist, the queue).
	remove *trackAction
	// onTracksChanged, if set, is called when tracks are added or dropped.
	onTracksChanged func()
	// Library membership of the rows is looked up lazily as they are shown,
	// see loadSaved.
	savedLoading bool
	savedFailed  bool
}

// trackAction is something a row's menu does with its track.
type trackAction struct {
	label string
	do    func(t spotify.Track)
}

type trackRow struct {
	root    *gtk.Box
	uri     string
	idx     *gtk.Label
	now     *gtk.Image
	cover   *cover
	title   *gtk.Label
	artists *artistLine
	album   *gtk.Label
	track   spotify.Track
	queue   *gtk.Button
	like    *gtk.Button
	more    *gtk.MenuButton
	dur     *gtk.Label
}

// Widths shared by the rows and the column header so the columns line up.
const (
	leadWidth = 32
	rowCover  = 40
)

func (v *trackListView) newRow() *trackRow {
	a := v.app
	r := &trackRow{}
	r.idx = label("", "dim-label", "numeric", "track-idx")
	r.idx.SetXalign(0.5)
	r.now = gtk.NewImageFromIconName("audio-volume-high-symbolic")
	r.now.AddCssClass("accent")
	r.now.AddCssClass("track-now")
	play := gtk.NewImageFromIconName("media-playback-start-symbolic")
	play.AddCssClass("track-play")
	lead := gtk.NewOverlay()
	lead.SetChild(&r.idx.Widget)
	r.idx.Unref()
	lead.AddOverlay(&r.now.Widget)
	r.now.Unref()
	lead.AddOverlay(&play.Widget)
	play.Unref()
	lead.SetSizeRequest(leadWidth, -1)

	r.title = label("", "track-title")
	r.artists = a.artistLabel("dim-label", "caption")
	center := vbox(2, &r.title.Widget, &r.artists.label.Widget)
	center.SetValign(gtk.AlignCenterValue)
	center.SetHexpand(true)
	r.title.SetMaxWidthChars(1)
	r.title.SetHexpand(true)
	r.artists.label.SetMaxWidthChars(1)

	r.album = label("", "dim-label")
	r.album.SetMaxWidthChars(1)
	r.album.SetHexpand(true)

	r.queue = button("", "list-add-symbolic", func() {
		a.queue(r.track)
	}, "flat", "circular", "queue")
	r.queue.SetValign(gtk.AlignCenterValue)
	r.queue.SetTooltipText("Add to Queue")

	r.like = button("", "sg-heart-symbolic", func() {
		saved, known := a.api.SavedCached(r.uri)
		if !known {
			return
		}
		r.like.SetSensitive(false)
		a.setSaved(r.uri, !saved)
	}, "flat", "circular", "like")
	r.like.SetValign(gtk.AlignCenterValue)

	r.more = v.rowMenu(r)

	r.dur = durationLabel("")

	r.root = hbox(12, &lead.Widget)
	r.root.AddCssClass("track-row")
	if v.showCovers {
		r.cover = newCover(a.tex, rowCover)
		appendTo(r.root, r.cover.widget())
	}
	for _, w := range []*gtk.Widget{&center.Widget, &r.album.Widget, &r.queue.Widget, &r.like.Widget, &r.more.Widget, &r.dur.Widget} {
		appendTo(r.root, w)
	}
	r.album.SetVisible(!v.hideAlbum)
	r.queue.SetVisible(!v.hideQueueAction)
	return r
}

// rowMenu offers what else can be done with a row's track. Its content is
// built each time it opens, so it lists the playlists as they are then.
func (v *trackListView) rowMenu(r *trackRow) *gtk.MenuButton {
	mb, pop := popoverButton("view-more-symbolic", "More", &vbox(0).Widget)
	mb.AddCssClass("flat")
	mb.AddCssClass("circular")
	mb.AddCssClass("more")
	mb.SetValign(gtk.AlignCenterValue)
	onShow(&pop.Widget, func() {
		box := v.app.trackMenu(r.track, v.remove, pop.Popdown)
		pop.SetChild(&box.Widget)
		box.Unref()
	})
	return mb
}

// spaceOf makes w take up its room without being seen or used.
func spaceOf(w *gtk.Widget) *gtk.Widget {
	w.SetOpacity(0)
	w.SetCanTarget(false)
	w.SetFocusable(false)
	return w
}

func durationLabel(text string) *gtk.Label {
	l := label(text, "dim-label", "numeric")
	l.SetXalign(1)
	l.SetWidthChars(5)
	return l
}

// columnHeader names the list's columns; it lines up with the rows above
// which it is placed. In a sortable list, clicking a column sorts by it.
func (v *trackListView) columnHeader(sortable bool) *gtk.Widget {
	idx := label("#", "track-column")
	idx.SetXalign(0.5)
	idx.SetSizeRequest(leadWidth, -1)
	box := hbox(12, &idx.Widget)
	if v.showCovers {
		gap := hbox(0)
		gap.SetSizeRequest(rowCover, -1)
		appendTo(box, &gap.Widget)
	}
	appendTo(box, v.textColumn("TITLE", orderTitle, sortable))
	if !v.hideAlbum {
		appendTo(box, v.textColumn("ALBUM", orderAlbum, sortable))
	}
	// Room for the row's queue, like and menu buttons: unseen copies of
	// them, so the widths match whatever the theme makes of them.
	for _, shown := range []bool{!v.hideQueueAction, true, true} {
		if shown {
			appendTo(box, spaceOf(&button("", "list-add-symbolic", nil, "flat", "circular").Widget))
		}
	}

	width := durationLabel("")
	dur := gtk.NewOverlay()
	dur.SetChild(&width.Widget)
	width.Unref()
	clock := gtk.NewImageFromIconName("preferences-system-time-symbolic")
	clock.SetTooltipText("Duration")
	clock.AddCssClass("track-column")
	var heading *gtk.Widget = &clock.Widget
	if sortable {
		heading = v.sortHeading(heading, orderDuration, true)
	}
	heading.SetHalign(gtk.AlignEndValue)
	dur.AddOverlay(heading)
	heading.Unref()
	appendTo(box, &dur.Widget)

	box.AddCssClass("track-columns")
	return &box.Widget
}

// textColumn heads a column that shares the row's spare width with the
// others; like the rows' labels it asks for next to none of its own.
func (v *trackListView) textColumn(name string, o trackOrder, sortable bool) *gtk.Widget {
	l := label(name, "track-column")
	if !sortable {
		l.SetHexpand(true)
		l.SetMaxWidthChars(1)
		return &l.Widget
	}
	space := hbox(0)
	space.SetHexpand(true)
	cell := gtk.NewOverlay()
	cell.SetChild(&space.Widget)
	space.Unref()
	heading := v.sortHeading(&l.Widget, o, false)
	heading.SetHalign(gtk.AlignStartValue)
	cell.AddOverlay(heading)
	heading.Unref()
	return &cell.Widget
}

// sortHeading makes content a button that cycles the list's sort through
// o, with an arrow showing the direction while o is the order.
func (v *trackListView) sortHeading(content *gtk.Widget, o trackOrder, arrowFirst bool) *gtk.Widget {
	arrow := gtk.NewImage()
	arrow.SetPixelSize(12)
	arrow.AddCssClass("track-column")
	box := hbox(4, content)
	if arrowFirst {
		box.Prepend(&arrow.Widget)
		arrow.Unref()
	} else {
		appendTo(box, &arrow.Widget)
	}
	b := gtk.NewButton()
	b.SetChild(&box.Widget)
	box.Unref()
	b.AddCssClass("flat")
	b.AddCssClass("column-sort")
	b.SetValign(gtk.AlignCenterValue)
	onClicked(b, func() { v.setSort(v.sort.cycle(o)) })
	v.onSortChanged(func() {
		active := v.sort.order == o
		arrow.SetVisible(active)
		if active {
			b.AddCssClass("sorted")
		} else {
			b.RemoveCssClass("sorted")
		}
		if v.sort.desc {
			arrow.SetFromIconName("pan-down-symbolic")
		} else {
			arrow.SetFromIconName("pan-up-symbolic")
		}
	})
	return &b.Widget
}

func (v *trackListView) build() {
	v.rows = map[uintptr]*trackRow{}
	v.bound = map[*trackRow]int{}
	v.fac = newFactory(
		func(it *gtk.ListItem) {
			r := v.newRow()
			v.rows[it.Ptr] = r
			it.SetChild(&r.root.Widget)
			r.root.Unref()
		},
		func(it *gtk.ListItem) {
			r := v.rows[it.Ptr]
			if r == nil {
				return
			}
			pos := int(it.GetPosition())
			v.bound[r] = pos
			v.update(r, pos)
		},
		func(it *gtk.ListItem) {
			delete(v.bound, v.rows[it.Ptr])
		},
	)
	v.tracks = v.all
	v.model = gtk.NewStringList(make([]string, len(v.tracks)))
	v.list = gtk.NewListView(gtk.NewNoSelection(v.model), &v.fac.f.ListItemFactory)
	v.list.SetSingleClickActivate(true)
	v.list.AddCssClass("track-list")
	onListActivate(v.list, func(pos int) {
		switch {
		case pos >= len(v.tracks):
		case v.onActivate != nil:
			v.onActivate(pos)
		default:
			v.app.play(v.contextURI, v.tracks[pos].URI)
		}
	})
	sw := scrolled(&v.list.Widget)
	if len(v.all) == 0 {
		v.root = messageView("No tracks here.")
		sw.Unref()
		return
	}
	v.more = spinner(24)
	v.more.SetVisible(false)
	v.more.SetMarginTop(6)
	v.more.SetMarginBottom(6)
	v.root = &vbox(0, &sw.Widget, &v.more.Widget).Widget
}

// allSaved hides the hearts of saved tracks until a row is hovered, for
// lists that hold nothing but saved tracks.
func (v *trackListView) allSaved() {
	if v.list != nil {
		v.list.AddCssClass("all-saved")
	}
}

func (v *trackListView) tracksChanged() {
	if v.onTracksChanged != nil {
		v.onTracksChanged()
	}
}

// dropURI takes every occurrence of uri out of the list. Unless the list is
// filtered or sorted, only those rows go, so the rest stay where they are.
func (v *trackListView) dropURI(uri string) {
	defer v.tracksChanged()
	if v.reordered() {
		v.all = slices.DeleteFunc(v.all, func(t spotify.Track) bool { return t.URI == uri })
		v.apply()
		return
	}
	for i := len(v.all) - 1; i >= 0; i-- {
		if v.all[i].URI == uri {
			v.all = slices.Delete(v.all, i, i+1)
			v.tracks = v.all
			v.model.Remove(uint32(i))
		}
	}
}

// setQuery shows only the tracks whose title, artists or album contain q.
func (v *trackListView) setQuery(q string) {
	q = strings.ToLower(strings.TrimSpace(q))
	if q == v.query {
		return
	}
	v.query = q
	v.apply()
}

func (v *trackListView) setSort(s trackSort) {
	if s == v.sort {
		return
	}
	v.sort = s
	v.apply()
	for _, f := range v.sortChanged {
		f()
	}
}

// onSortChanged runs f now and whenever the list's sort changes.
func (v *trackListView) onSortChanged(f func()) {
	v.sortChanged = append(v.sortChanged, f)
	f()
}

// adopt takes over the filter and sort the user set on old, which v
// replaces.
func (v *trackListView) adopt(old *trackListView) {
	v.setSort(old.sort)
	if v.filter != nil && old.filter != nil {
		v.filter.SetText(old.filter.GetText())
	}
}

// reordered reports whether the shown tracks differ from all.
func (v *trackListView) reordered() bool { return v.query != "" || v.sort != trackSort{} }

// apply recomputes the shown tracks from all, query and order.
func (v *trackListView) apply() {
	shown := v.all
	if v.reordered() {
		shown = slices.Clone(v.all)
		if v.query != "" {
			shown = slices.DeleteFunc(shown, func(t spotify.Track) bool { return !matches(t, v.query) })
		}
		v.sort.sortTracks(shown)
	}
	n := uint32(len(v.tracks))
	v.tracks = shown
	v.model.Splice(0, n, make([]string, len(shown)))
}

// appendTracks adds a loaded batch at the end of the source order.
func (v *trackListView) appendTracks(more []spotify.Track) {
	v.all = append(v.all, more...)
	defer v.tracksChanged()
	if v.reordered() {
		v.apply()
		return
	}
	n := uint32(len(v.tracks))
	v.tracks = v.all
	v.model.Splice(n, 0, make([]string, len(more)))
}

func (v *trackListView) update(r *trackRow, pos int) {
	if pos >= len(v.tracks) {
		return
	}
	t := v.tracks[pos]
	if v.onNearEnd != nil && pos >= len(v.tracks)-3 {
		v.onNearEnd()
	}
	current := v.app.currentURI() == t.URI
	r.now.SetVisible(current)
	if current {
		r.idx.SetText("")
		r.title.AddCssClass("accent")
	} else {
		r.idx.SetText(fmt.Sprint(pos + 1))
		r.title.RemoveCssClass("accent")
	}
	r.title.SetText(t.Name)
	r.title.SetTooltipText(t.Name)
	r.artists.set("", t.Artists, "")
	r.album.SetText(t.Album.Name)
	r.dur.SetText(fmtDuration(int64(t.DurationMs)))
	if r.cover != nil {
		r.cover.setURL(spotify.SmallestImage(t.Album.Images, 64))
	}
	r.uri = t.URI
	r.track = t
	saved, known := v.app.api.SavedCached(t.URI)
	setLikeIcon(r.like, saved, known)
	if !known {
		v.loadSaved(pos)
	}
}

// setLikeIcon shows a filled heart for saved items and an outline that
// appears on hover for the rest; unknown state shows nothing.
func setLikeIcon(b *gtk.Button, saved, known bool) {
	b.SetSensitive(known)
	if saved {
		b.SetIconName("sg-heart-filled-symbolic")
		b.AddCssClass("saved")
		b.SetTooltipText("Remove from Liked Songs")
	} else {
		b.SetIconName("sg-heart-symbolic")
		b.RemoveCssClass("saved")
		b.SetTooltipText("Save to Liked Songs")
	}
}

// loadSaved looks up library membership for the next batch of tracks from
// id whose state is unknown and refreshes the rows once it is. Rows ask for
// it as they are shown, so only what is scrolled into view is fetched.
func (v *trackListView) loadSaved(from int) {
	if v.savedLoading || v.savedFailed {
		return
	}
	var uris []string
	for i := from; i < len(v.tracks) && len(uris) < 50; i++ {
		uri := v.tracks[i].URI
		if _, known := v.app.api.SavedCached(uri); !known && uri != "" {
			uris = append(uris, uri)
		}
	}
	if len(uris) == 0 {
		return
	}
	v.savedLoading = true
	a := v.app
	a.async(func() (func(), error) {
		_, err := a.api.Saved(a.ctx, uris)
		return func() {
			v.savedLoading = false
			if err != nil {
				a.log.Warn("library lookup", "error", err)
				v.savedFailed = true
			}
			v.refresh()
		}, nil
	})
}

func (v *trackListView) refresh() {
	for r, pos := range v.bound {
		v.update(r, pos)
	}
}

func (v *trackListView) release() { v.fac.release() }

// endless makes v load more tracks as the user nears the end of the list.
// fetch returns the next batch (called off the main thread); done reports
// whether the source is exhausted.
func (v *trackListView) endless(fetch func(ctx context.Context) ([]spotify.Track, error), done func() bool) {
	a := v.app
	fetching := false
	v.onNearEnd = func() {
		if fetching || done() || v.more == nil {
			return
		}
		fetching = true
		v.more.SetVisible(true)
		// Hold the list while loading; the page may be closed meanwhile.
		v.root.Ref()
		a.async(func() (func(), error) {
			more, err := fetch(a.ctx)
			return func() {
				defer v.root.Unref()
				fetching = false
				v.more.SetVisible(false)
				if err != nil {
					a.log.Warn("load more tracks", "error", err)
					return
				}
				v.appendTracks(more)
			}, nil
		})
	}
}

// newTrackList builds a bare track list (no header), e.g. for a tab.
func (a *App) newTrackList(contextURI string, tracks []spotify.Track, showCovers bool) *trackListView {
	v := &trackListView{all: tracks, contextURI: contextURI, app: a, showCovers: showCovers}
	v.build()
	return v
}
