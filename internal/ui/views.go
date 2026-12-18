package ui

import (
	"context"
	"fmt"

	"codeberg.org/puregotk/puregotk/v4/adw"
	"codeberg.org/puregotk/puregotk/v4/gtk"

	"github.com/nils/spotify/internal/spotify"
)

// fmtDuration renders milliseconds as m:ss (or h:mm:ss).
func fmtDuration(ms int64) string {
	if ms < 0 {
		ms = 0
	}
	s := ms / 1000
	h, m, sec := s/3600, (s%3600)/60, s%60
	if h > 0 {
		return fmt.Sprintf("%d:%02d:%02d", h, m, sec)
	}
	return fmt.Sprintf("%d:%02d", m, sec)
}

// ---------------------------------------------------------------------------
// login / status views

type loginView struct {
	page    *adw.StatusPage
	openBtn *gtk.Button
	link    *gtk.LinkButton
	spinner *gtk.Spinner
	url     string
}

func newLoginView(a *App) *loginView {
	v := &loginView{page: adw.NewStatusPage()}
	v.page.SetIconName(appID)
	v.page.SetTitle("spotify-go")
	v.page.SetDescription("Connecting to Spotify…")
	v.spinner = spinner(32)
	v.openBtn = button("Open Login Page", "", func() {
		if v.url != "" {
			a.openURL(v.url)
		}
	}, "pill", "suggested-action")
	v.openBtn.SetVisible(false)
	v.link = gtk.NewLinkButtonWithLabel("https://accounts.spotify.com", "Copy of the login link")
	v.link.SetVisible(false)
	box := vbox(12, &v.spinner.Widget, &v.openBtn.Widget, &v.link.Widget)
	box.SetHalign(gtk.AlignCenterValue)
	v.page.SetChild(&box.Widget)
	box.Unref()
	return v
}

func (v *loginView) setURL(u string) {
	v.url = u
	v.page.SetDescription("Log in with your Spotify Premium account.\nA browser window should open; if not, use the button below.")
	v.link.SetUri(u)
	v.link.SetVisible(true)
	v.openBtn.SetVisible(true)
}

func (v *loginView) setError(msg string) {
	v.page.SetIconName("dialog-error-symbolic")
	v.page.SetDescription(escape(msg))
	v.spinner.SetVisible(false)
	v.openBtn.SetVisible(false)
	v.link.SetVisible(false)
}

func loadingView() *gtk.Widget {
	s := spinner(32)
	s.SetHalign(gtk.AlignCenterValue)
	s.SetValign(gtk.AlignCenterValue)
	s.SetVexpand(true)
	return &s.Widget
}

func messageView(msg string) *gtk.Widget {
	p := adw.NewStatusPage()
	p.SetDescription(escape(msg))
	p.SetVexpand(true)
	return &p.Widget
}

// ---------------------------------------------------------------------------
// track list

type trackListView struct {
	app        *App
	root       *gtk.Widget
	model      *gtk.StringList
	fac        *factory
	tracks     []spotify.Track
	contextURI string
	showCovers bool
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
	// Library membership of the rows is looked up lazily as they are shown,
	// see loadSaved.
	savedLoading bool
	savedFailed  bool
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
	dur     *gtk.Label
}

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
	lead.SetSizeRequest(32, -1)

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

	r.dur = label("", "dim-label", "numeric")
	r.dur.SetXalign(1)
	r.dur.SetWidthChars(5)

	r.root = hbox(12, &lead.Widget)
	r.root.AddCssClass("track-row")
	if v.showCovers {
		r.cover = newCover(a.tex, 40)
		appendTo(r.root, r.cover.widget())
	}
	for _, w := range []*gtk.Widget{&center.Widget, &r.album.Widget, &r.queue.Widget, &r.like.Widget, &r.dur.Widget} {
		appendTo(r.root, w)
	}
	r.album.SetVisible(!v.hideAlbum)
	r.queue.SetVisible(!v.hideQueueAction)
	return r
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
	v.model = gtk.NewStringList(make([]string, len(v.tracks)))
	list := gtk.NewListView(gtk.NewNoSelection(v.model), &v.fac.f.ListItemFactory)
	list.SetSingleClickActivate(true)
	list.AddCssClass("track-list")
	onListActivate(list, func(pos int) {
		switch {
		case pos >= len(v.tracks):
		case v.onActivate != nil:
			v.onActivate(pos)
		default:
			v.app.play(v.contextURI, v.tracks[pos].URI)
		}
	})
	sw := scrolled(&list.Widget)
	if len(v.tracks) == 0 {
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
				n := uint32(len(v.tracks))
				v.tracks = append(v.tracks, more...)
				v.model.Splice(n, 0, make([]string, len(more)))
			}, nil
		})
	}
}

// newTrackList builds a bare track list (no header), e.g. for a tab.
func (a *App) newTrackList(contextURI string, tracks []spotify.Track, showCovers bool) *trackListView {
	v := &trackListView{tracks: tracks, contextURI: contextURI, app: a, showCovers: showCovers}
	v.build()
	return v
}

type header struct {
	title string
	sub   string // markup
	cover string
	extra []*gtk.Widget
}

type trackPage struct {
	root *gtk.Widget
	list *trackListView
}

func (p trackPage) page() page {
	return page{view: p.root, list: p.list, cleanup: []func(){p.list.release}}
}

// newTrackPage builds a page with a cover/title header over a track list.
// The header's extra widgets are placed after Play and Shuffle.
func (a *App) newTrackPage(h header, contextURI string, tracks []spotify.Track, showCovers bool) trackPage {
	v := a.newTrackList(contextURI, tracks, showCovers)

	cov := newCover(a.tex, 160)
	cov.setURL(h.cover)
	buttons := hbox(8,
		&button("Play", "media-playback-start-symbolic", func() {
			if len(v.tracks) > 0 {
				a.play(contextURI, v.tracks[0].URI)
			}
		}, "pill", "suggested-action").Widget,
		&button("Shuffle", "media-playlist-shuffle-symbolic", func() {
			if len(v.tracks) > 0 {
				a.playShuffled(contextURI, v.tracks)
			}
		}, "pill").Widget,
	)
	for _, w := range h.extra {
		appendTo(buttons, w)
	}
	buttons.SetMarginTop(6)
	sub := a.artistLabel("dim-label")
	sub.label.SetMarkup(h.sub)
	sub.label.SetTooltipMarkup(h.sub)
	stats := label(fmt.Sprintf("%d tracks · %s", len(tracks), fmtDuration(totalMs(tracks))), "dim-label", "caption")
	info := vbox(4, &label(h.title, "title-1").Widget, &sub.label.Widget, &stats.Widget, &buttons.Widget)
	info.SetValign(gtk.AlignCenterValue)
	info.SetHexpand(true)
	head := hbox(18, cov.widget(), &info.Widget)
	head.AddCssClass("page-header")

	root := vbox(0, &head.Widget, v.root)
	return trackPage{root: &root.Widget, list: v}
}

func totalMs(tracks []spotify.Track) int64 {
	var t int64
	for _, tr := range tracks {
		t += int64(tr.DurationMs)
	}
	return t
}

// newLikeButton toggles uri (an album or artist) in the user's library.
// saved is the current state; the button says "Like" while the item is not
// in the library and "Dislike" while it is.
func (a *App) newLikeButton(uri string, saved bool) *gtk.Button {
	b := gtk.NewButton()
	b.AddCssClass("pill")
	content := adw.NewButtonContent()
	b.SetChild(&content.Widget)
	content.Unref()
	render := func() {
		if saved {
			content.SetLabel("Dislike")
			content.SetIconName("sg-heart-filled-symbolic")
		} else {
			content.SetLabel("Like")
			content.SetIconName("sg-heart-symbolic")
		}
	}
	onClicked(b, func() {
		want := !saved
		b.SetSensitive(false)
		b.Ref()
		a.setSaved(uri, want, func(ok bool) {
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

// ---------------------------------------------------------------------------
// grids

type cardData struct {
	title, sub, img string
	artists         []spotify.Artist // linked, shown after sub
	round           bool             // artist picture
	onTap           func()
}

type card struct {
	root    *gtk.Box
	cover   *cover
	avatar  *avatar
	title   *gtk.Label
	artists *artistLine
}

const cardSize = 160

func (a *App) newCard(round bool) *card {
	c := &card{}
	var pic *gtk.Widget
	if round {
		c.avatar = newAvatar(a.tex, cardSize, "")
		pic = c.avatar.widget()
	} else {
		c.cover = newCover(a.tex, cardSize)
		pic = c.cover.widget()
	}
	c.title = label("", "heading")
	c.title.SetMaxWidthChars(1)
	c.artists = a.artistLabel("dim-label", "caption")
	c.artists.label.SetMaxWidthChars(1)
	c.root = vbox(4, pic, &c.title.Widget, &c.artists.label.Widget)
	c.root.SetSizeRequest(cardSize, -1)
	c.root.AddCssClass("card-item")
	if round {
		c.title.SetXalign(0.5)
		c.artists.label.SetXalign(0.5)
	}
	return c
}

func (c *card) set(d cardData) {
	c.title.SetText(d.title)
	c.title.SetTooltipText(d.title)
	c.artists.set(d.sub, d.artists, "")
	if c.avatar != nil {
		c.avatar.set(d.title, d.img)
	} else {
		c.cover.setURL(d.img)
	}
}

// newGrid is a scrolling, virtualised grid of cards.
func (a *App) newGrid(cards []cardData) page {
	if len(cards) == 0 {
		return page{view: messageView("Nothing here yet.")}
	}
	round := cards[0].round
	items := map[uintptr]*card{}
	fac := newFactory(
		func(it *gtk.ListItem) {
			c := a.newCard(round)
			items[it.Ptr] = c
			it.SetChild(&c.root.Widget)
			c.root.Unref()
		},
		func(it *gtk.ListItem) {
			if c, pos := items[it.Ptr], int(it.GetPosition()); c != nil && pos < len(cards) {
				c.set(cards[pos])
			}
		},
		nil,
	)
	model := gtk.NewStringList(make([]string, len(cards)))
	grid := gtk.NewGridView(gtk.NewNoSelection(model), &fac.f.ListItemFactory)
	grid.SetMaxColumns(24)
	grid.SetMinColumns(2)
	grid.SetSingleClickActivate(true)
	grid.AddCssClass("card-grid")
	onGridActivate(grid, func(pos int) {
		if pos < len(cards) {
			cards[pos].onTap()
		}
	})
	return page{view: &scrolled(&grid.Widget).Widget, cleanup: []func(){fac.release}}
}

// newCardFlow lays a few cards out in a wrapping, non-scrolling flow for
// embedding in a scrolling page.
func (a *App) newCardFlow(cards []cardData) *gtk.Widget {
	fb := gtk.NewFlowBox()
	fb.SetSelectionMode(gtk.SelectionNoneValue)
	fb.SetActivateOnSingleClick(true)
	fb.SetHomogeneous(true)
	fb.SetMaxChildrenPerLine(24)
	fb.SetMinChildrenPerLine(1)
	fb.SetColumnSpacing(6)
	fb.SetRowSpacing(6)
	fb.SetValign(gtk.AlignStartValue)
	fb.AddCssClass("card-grid")
	for _, d := range cards {
		c := a.newCard(d.round)
		c.set(d)
		fb.Append(&c.root.Widget)
		c.root.Unref()
	}
	onChildActivated(fb, func(i int) {
		if i < len(cards) {
			cards[i].onTap()
		}
	})
	return &fb.Widget
}

func (a *App) albumCards(albums []spotify.Album) []cardData {
	cards := make([]cardData, 0, len(albums))
	for _, al := range albums {
		sub := ""
		if len(al.ReleaseDate) >= 4 {
			sub = al.ReleaseDate[:4] + " · "
		}
		cards = append(cards, cardData{
			title: al.Name, sub: sub, artists: al.Artists,
			img:   spotify.SmallestImage(al.Images, 300),
			onTap: func() { a.showAlbum(al) },
		})
	}
	return cards
}

func (a *App) artistCards(artists []spotify.Artist) []cardData {
	cards := make([]cardData, 0, len(artists))
	for _, ar := range artists {
		cards = append(cards, cardData{
			title: ar.Name, sub: "Artist", round: true,
			img:   spotify.SmallestImage(ar.Images, 300),
			onTap: func() { a.showArtist(ar) },
		})
	}
	return cards
}

func (a *App) playlistCards(pls []spotify.Playlist) []cardData {
	cards := make([]cardData, 0, len(pls))
	for _, pl := range pls {
		cards = append(cards, cardData{
			title: pl.Name, sub: "By " + pl.Owner.DisplayName,
			img:   spotify.SmallestImage(pl.Images, 300),
			onTap: func() { a.showPlaylist(pl) },
		})
	}
	return cards
}

// ---------------------------------------------------------------------------
// search

type searchView struct {
	app     *App
	root    *gtk.Widget
	stack   *gtk.Stack
	results *gtk.Widget
	tracks  *trackListView
	cleanup []func()
	query   string
}

func newSearchView(a *App) *searchView {
	v := &searchView{app: a, stack: gtk.NewStack()}
	empty := adw.NewStatusPage()
	empty.SetIconName("system-search-symbolic")
	empty.SetTitle("Search Spotify")
	empty.SetDescription("Find tracks, albums, artists and playlists with the search field at the top right.")
	v.stack.AddNamed(&empty.Widget, "empty")
	empty.Unref()
	loading := loadingView()
	v.stack.AddNamed(loading, "loading")
	loading.Unref()
	v.root = &v.stack.Widget
	return v
}

func (v *searchView) search(q string) {
	a := v.app
	v.query = q
	v.stack.SetVisibleChildName("loading")
	a.async(func() (func(), error) {
		res, err := a.api.Search(a.ctx, q, 20)
		if err != nil {
			return func() {
				if v.query == q {
					v.stack.SetVisibleChildName("empty")
				}
				a.showError(err)
			}, nil
		}
		return func() {
			if v.query == q {
				v.show(res)
			}
		}, nil
	})
}

func (v *searchView) show(res *spotify.SearchResult) {
	a := v.app
	v.clear()

	// Search results play the track alone (no context).
	v.tracks = a.newTrackList("", res.Tracks.Items, true)
	v.cleanup = append(v.cleanup, v.tracks.release)

	stack := adw.NewViewStack()
	stack.SetVexpand(true)
	add := func(view *gtk.Widget, name, title, icon string) {
		stack.AddTitledWithIcon(view, name, title, icon)
		view.Unref()
	}
	add(v.tracks.root, "tracks", fmt.Sprintf("Tracks (%d)", len(res.Tracks.Items)), "audio-x-generic-symbolic")
	for _, g := range []struct {
		name, title, icon string
		cards             []cardData
	}{
		{"albums", "Albums", "media-optical-cd-audio-symbolic", a.albumCards(res.Albums.Items)},
		{"artists", "Artists", "avatar-default-symbolic", a.artistCards(res.Artists.Items)},
		{"playlists", "Playlists", "view-list-symbolic", a.playlistCards(res.Playlists.Items)},
	} {
		p := a.newGrid(g.cards)
		v.cleanup = append(v.cleanup, p.cleanup...)
		add(p.view, g.name, fmt.Sprintf("%s (%d)", g.title, len(g.cards)), g.icon)
	}

	switcher := adw.NewViewSwitcher()
	switcher.SetStack(stack)
	switcher.SetPolicy(adw.ViewSwitcherPolicyWideValue)
	switcher.SetHalign(gtk.AlignStartValue)
	switcher.AddCssClass("page-switcher")

	v.results = &vbox(0, &switcher.Widget, &stack.Widget).Widget
	v.stack.AddNamed(v.results, "results")
	v.results.Unref()
	v.stack.SetVisibleChildName("results")
	if a.current != nil && a.current.view.Ptr == v.root.Ptr {
		a.currentList = v.tracks
	}
}

func (v *searchView) clear() {
	for _, f := range v.cleanup {
		f()
	}
	v.cleanup = nil
	if v.results != nil {
		v.stack.Remove(v.results)
		v.results = nil
	}
	if v.app.currentList == v.tracks {
		v.app.currentList = nil
	}
	v.tracks = nil
}

// ---------------------------------------------------------------------------
// Web API setup (developer app client id + OAuth)

type setupView struct {
	root    *gtk.Widget
	entry   *gtk.Entry
	button  *gtk.Button
	status  *gtk.Label
	link    *gtk.LinkButton
	spinner *gtk.Spinner
}

func newSetupView(a *App) *setupView {
	v := &setupView{}
	v.entry = gtk.NewEntry()
	v.entry.SetPlaceholderText("Client ID from the Spotify developer dashboard")
	v.entry.SetHexpand(true)
	onEntryActivate(v.entry, a.connectWebAPI)
	v.button = button("Connect", "", func() { a.connectWebAPI(v.entry.GetText()) }, "suggested-action")
	form := hbox(0, &v.entry.Widget, &v.button.Widget)
	form.AddCssClass("linked")

	v.status = wrapLabel("")
	v.status.SetHexpand(true)
	v.spinner = spinner(16)
	v.spinner.SetVisible(false)
	v.link = gtk.NewLinkButtonWithLabel("https://accounts.spotify.com", "Open the approval page again")
	v.link.SetVisible(false)
	v.link.SetHalign(gtk.AlignStartValue)

	redirect := ""
	if a.cfg != nil {
		redirect = fmt.Sprintf("http://127.0.0.1:%d/callback", a.cfg.WebAPIPort)
	}
	steps := wrapLabel("")
	steps.SetMarkup(
		"Playback works through your Spotify account directly, but Spotify only allows <b>search and library</b> " +
			"access through a registered app. This takes a minute and is done once:\n\n" +
			"1. Open the developer dashboard (link below) and click <b>Create app</b>.\n" +
			"2. Name and description: anything, e.g. <i>spotify-go</i>.\n" +
			"3. Redirect URI: <tt>" + escape(redirect) + "</tt> (click <b>Add</b>).\n" +
			"4. Under <i>Which API/SDKs are you planning to use?</i> tick <b>Web API</b>, accept the terms, <b>Save</b>.\n" +
			"5. Open the app's <b>Settings</b> and copy the <b>Client ID</b> into the field below.\n\n" +
			"The app runs in Spotify's development mode, which requires your account to have Premium.")
	steps.SetSelectable(true)
	dash := gtk.NewLinkButtonWithLabel("https://developer.spotify.com/dashboard", "developer.spotify.com/dashboard")
	dash.SetHalign(gtk.AlignStartValue)

	box := vbox(12,
		&label("Connect the Spotify Web API", "title-1").Widget,
		&steps.Widget,
		&dash.Widget,
		&form.Widget,
		&hbox(8, &v.spinner.Widget, &v.status.Widget).Widget,
		&v.link.Widget,
	)
	box.AddCssClass("page")
	clamp := adw.NewClamp()
	clamp.SetMaximumSize(640)
	clamp.SetChild(&box.Widget)
	box.Unref()
	v.root = &scrolled(&clamp.Widget).Widget
	return v
}

func (v *setupView) reset() {
	v.setStatus("", false)
	v.link.SetVisible(false)
	v.busy(false)
}

func (v *setupView) setStatus(msg string, isErr bool) {
	v.status.SetText(msg)
	if isErr {
		v.status.AddCssClass("error")
	} else {
		v.status.RemoveCssClass("error")
	}
}

func (v *setupView) setLink(u string) {
	v.link.SetUri(u)
	v.link.SetVisible(true)
}

func (v *setupView) busy(b bool) {
	v.spinner.SetVisible(b)
	v.button.SetSensitive(!b)
}
