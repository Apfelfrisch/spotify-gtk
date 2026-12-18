// Package ui is the GTK 4 / libadwaita desktop interface.
package ui

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"codeberg.org/puregotk/puregotk/v4/adw"
	"codeberg.org/puregotk/puregotk/v4/gdk"
	"codeberg.org/puregotk/puregotk/v4/gio"
	"codeberg.org/puregotk/puregotk/v4/gtk"

	"github.com/nils/spotify/internal/apicache"
	"github.com/nils/spotify/internal/backend"
	"github.com/nils/spotify/internal/config"
	"github.com/nils/spotify/internal/diskcache"
	"github.com/nils/spotify/internal/images"
	"github.com/nils/spotify/internal/spotify"
	"github.com/nils/spotify/internal/station"
	"github.com/nils/spotify/internal/webapi"
)

const appID = "dev.nils.spotify-go"

//go:embed style.css
var styleCSS string

//go:embed spotify-go.png
var appIconPNG []byte

func init() {
	// GTK must only be used from the thread that started it.
	runtime.LockOSThread()
}

// App is the desktop application.
type App struct {
	adw   *adw.Application
	win   *adw.ApplicationWindow
	be    *backend.Backend
	radio *station.Client
	api   *spotify.Client
	web   *webapi.Client
	cache *apicache.Cache
	cfg   *config.Config
	tex   *textures
	log   *slog.Logger

	apiStore *diskcache.Store

	ctx    context.Context
	cancel context.CancelFunc

	// AutoOpenBrowser opens the OAuth login page automatically.
	AutoOpenBrowser bool
	// StartURI is played as soon as the player is ready (optional).
	StartURI string

	user *spotify.User
	// playlists are the ones in the user's library, as the sidebar lists them.
	playlists []spotify.Playlist
	// latestLiked holds the most recently liked songs, for Liked Songs'
	// cover on Home.
	latestLiked []spotify.Track

	// player state (main thread only)
	track      *backend.Track
	clock      playClock
	volume     float64 // percent, of the device that plays
	lastVolume float64
	remote     *backend.Device
	contextURI string

	bar     *playerBar
	devices *devicePanel
	side    *sidebar
	login   *loginView
	setup   *setupView

	root        *gtk.Stack
	toasts      *adw.ToastOverlay
	content     *adw.Bin
	contentPage *adw.NavigationPage
	viewTitle   *adw.WindowTitle
	backBtn     *gtk.Button
	searchEntry *gtk.SearchEntry
	history     []*histEntry
	current     *histEntry
	currentList *trackListView
	search      *searchView
	queuePanel  *queuePanel

	loginMu  sync.Mutex
	loginURL string
	started  bool
}

// histEntry is a page in the navigation history. It owns one reference to
// view, dropped by release when the page is discarded. A transient page is
// discarded rather than kept in the history when another page opens.
type histEntry struct {
	title string
	nav   string
	page
	transient bool
	released  bool
	cancel    context.CancelFunc // ends the page's loads, if set
}

func (e *histEntry) release() {
	if e.cancel != nil {
		e.cancel()
	}
	e.page.release()
	e.released = true
}

// New prepares the UI; Web API responses are cached in apiStore. Call
// SetBackend and SetConfig before Run.
func New(log *slog.Logger, imgCache *images.Cache, apiStore *diskcache.Store) *App {
	a := &App{log: log, tex: newTextures(imgCache, 400), apiStore: apiStore, AutoOpenBrowser: true, clock: playClock{now: time.Now}}
	a.ctx, a.cancel = context.WithCancel(context.Background())
	a.adw = adw.NewApplication(appID, gio.GApplicationNonUniqueValue)
	return a
}

// SetBackend wires the player.
func (a *App) SetBackend(be *backend.Backend) {
	a.be = be
	a.radio = station.New(be.Token)
}

// SetConfig wires the config and builds the Web API client from it.
func (a *App) SetConfig(cfg *config.Config) {
	a.cfg = cfg
	a.buildWebAPI(cfg.WebAPIClientID)
}

func (a *App) buildWebAPI(clientID string) {
	auth := webapi.NewAuth(clientID, a.cfg.WebAPIPort, a.cfg.TokenPath)
	a.web = webapi.NewClient(auth)
	a.cache = apicache.New(a.web, a.apiStore, a.log)
	a.api = spotify.New(a.cache)
}

func (a *App) webAPIReady() bool {
	return a.cfg != nil && a.cfg.WebAPIClientID != "" && a.web.Auth().HasToken()
}

// Context is cancelled when the UI shuts down; use it for the backend.
func (a *App) Context() context.Context { return a.ctx }

// LoginURL is safe to call from any goroutine.
func (a *App) LoginURL(u string) {
	a.loginMu.Lock()
	a.loginURL = u
	started := a.started
	a.loginMu.Unlock()
	if started {
		runOnMain(func() { a.applyLoginURL(u) })
	}
}

func (a *App) applyLoginURL(u string) {
	a.login.setURL(u)
	if a.AutoOpenBrowser {
		a.openURL(u)
	}
}

func (a *App) openURL(u string) {
	l := gtk.NewUriLauncher(u)
	l.Launch(&a.win.Window, nil, nil, 0)
	l.Unref()
}

// Run shows the window and blocks until it closes.
func (a *App) Run() int {
	activate := func(gio.Application) {
		if a.win != nil {
			a.win.Present()
			return
		}
		a.build()
		a.loginMu.Lock()
		a.started = true
		u := a.loginURL
		a.loginMu.Unlock()
		if u != "" {
			a.applyLoginURL(u)
		}
		go a.waitReady()
		go a.eventLoop()
		every(500*time.Millisecond, a.tick)
	}
	shutdown := func(gio.Application) { a.cancel() }
	a.adw.ConnectActivate(&activate)
	a.adw.ConnectShutdown(&shutdown)
	return int(a.adw.Run(int32(len(os.Args[:1])), os.Args[:1]))
}

func (a *App) build() {
	display := gdk.DisplayGetDefault()
	css := gtk.NewCssProvider()
	css.LoadFromString(styleCSS)
	gtk.StyleContextAddProviderForDisplay(display, css, uint32(gtk.STYLE_PROVIDER_PRIORITY_APPLICATION))
	a.installIcons(display)
	gtk.WindowSetDefaultIconName(appID)

	a.applyColorScheme()
	a.win = adw.NewApplicationWindow(&a.adw.Application)
	a.win.SetTitle("spotify-go")
	a.win.SetDefaultSize(1180, 760)
	a.win.SetSizeRequest(720, 480)

	a.login = newLoginView(a)
	a.setup = newSetupView(a)
	a.bar = newPlayerBar(a)
	a.devices = newDevicePanel(a)
	a.side = newSidebar(a)
	a.search = newSearchView(a)

	a.backBtn = button("", "go-previous-symbolic", a.back)
	a.backBtn.SetTooltipText("Back")
	a.backBtn.SetVisible(false)
	a.viewTitle = adw.NewWindowTitle("", "")
	a.searchEntry = gtk.NewSearchEntry()
	a.searchEntry.SetPlaceholderText("Search")
	a.searchEntry.SetSizeRequest(260, -1)
	onSearch(a.searchEntry, func(q string) {
		q = strings.TrimSpace(q)
		if q == "" {
			return
		}
		a.showSearch()
		a.search.search(q)
	})

	header := adw.NewHeaderBar()
	header.PackStart(&a.backBtn.Widget)
	a.backBtn.Unref()
	header.SetTitleWidget(&a.viewTitle.Widget)
	a.viewTitle.Unref()
	header.PackEnd(&a.searchEntry.Widget)
	a.searchEntry.Unref()
	header.PackEnd(&a.devices.button.Widget)
	a.devices.button.Unref()

	a.content = adw.NewBin()
	a.content.SetVexpand(true)
	contentView := adw.NewToolbarView()
	contentView.AddTopBar(&header.Widget)
	header.Unref()
	a.queuePanel = newQueuePanel(a, &a.content.Widget, a.bar.queueBtn)
	a.content.Unref()
	contentView.SetContent(&a.queuePanel.view.Widget)
	a.queuePanel.view.Unref()
	a.contentPage = adw.NewNavigationPage(&contentView.Widget, "Home")
	contentView.Unref()

	split := adw.NewNavigationSplitView()
	split.SetSidebar(a.side.page)
	a.side.page.Unref()
	split.SetContent(a.contentPage)
	a.contentPage.Unref()
	split.SetMinSidebarWidth(200)
	split.SetMaxSidebarWidth(300)

	mainView := adw.NewToolbarView()
	mainView.SetContent(&split.Widget)
	split.Unref()
	bottom := vbox(0, a.bar.root, &a.devices.strip.Widget)
	mainView.AddBottomBar(&bottom.Widget)
	bottom.Unref()
	mainView.SetBottomBarStyle(adw.ToolbarRaisedBorderValue)

	a.root = gtk.NewStack()
	a.root.SetTransitionType(gtk.StackTransitionTypeCrossfadeValue)
	a.root.AddNamed(&a.login.page.Widget, "login")
	a.login.page.Unref()
	a.root.AddNamed(&mainView.Widget, "main")
	mainView.Unref()
	a.root.SetVisibleChildName("login")
	a.toasts = adw.NewToastOverlay()
	a.toasts.SetChild(&a.root.Widget)
	a.root.Unref()
	a.win.SetContent(&a.toasts.Widget)
	a.toasts.Unref()

	keys := gtk.NewEventControllerKey()
	keys.SetPropagationPhase(gtk.PhaseCaptureValue)
	keys.ConnectKeyPressed(&keyPressed)
	handlers[keys.Ptr] = a.onKey
	a.win.AddController(&keys.EventController)

	a.win.Present()
}

var keyPressed = func(c gtk.EventControllerKey, keyval, _ uint32, mods gdk.ModifierType) bool {
	if f, ok := handler[func(uint32, gdk.ModifierType) bool](c.Ptr); ok {
		return f(keyval, mods)
	}
	return false
}

// onKey: space toggles play/pause unless typing; ctrl+f focuses search.
func (a *App) onKey(keyval uint32, mods gdk.ModifierType) bool {
	if a.root.GetVisibleChildName() != "main" {
		return false
	}
	switch {
	case keyval == uint32(gdk.KEY_f) && mods&gdk.ControlMaskValue != 0:
		a.searchEntry.GrabFocus()
		return true
	case keyval == uint32(gdk.KEY_space) && mods&gdk.ControlMaskValue == 0 && !a.typing():
		a.playPause()
		return true
	}
	return false
}

func (a *App) typing() bool {
	f := a.win.GetFocus()
	if f == nil {
		return false
	}
	defer f.Unref()
	return f.GetCssName() == "text"
}

// installIcons makes the app icon and the heart icons, which the system
// theme may lack, available through the icon theme. Symbolic icons are only
// recoloured when they are part of a theme, hence the hicolor layout.
func (a *App) installIcons(display *gdk.Display) {
	dir := filepath.Join(os.TempDir(), fmt.Sprintf("spotify-go-icons-%d", os.Getuid()))
	files := map[string][]byte{
		"256x256/apps/" + appID + ".png":                appIconPNG,
		"scalable/actions/sg-heart-symbolic.svg":        []byte(heartSVG),
		"scalable/actions/sg-heart-filled-symbolic.svg": []byte(heartFilledSVG),
		"scalable/actions/sg-devices-symbolic.svg":      []byte(devicesSVG),
	}
	for name, data := range files {
		path := filepath.Join(dir, "hicolor", name)
		err := os.MkdirAll(filepath.Dir(path), 0o755)
		if err == nil {
			err = os.WriteFile(path, data, 0o644)
		}
		if err != nil {
			a.log.Warn("icons", "error", err)
		}
	}
	gtk.IconThemeGetForDisplay(display).AddSearchPath(dir)
}

const (
	heartSVG       = `<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16" viewBox="0 0 24 24"><path fill="#2e3436" d="M16.5 3c-1.74 0-3.41.81-4.5 2.09C10.91 3.81 9.24 3 7.5 3 4.42 3 2 5.42 2 8.5c0 3.78 3.4 6.86 8.55 11.54L12 21.35l1.45-1.32C18.6 15.36 22 12.28 22 8.5 22 5.42 19.58 3 16.5 3zm-4.4 15.55l-.1.1-.1-.1C7.14 14.24 4 11.39 4 8.5 4 6.5 5.5 5 7.5 5c1.54 0 3.04.99 3.57 2.36h1.87C13.46 5.99 14.96 5 16.5 5c2 0 3.5 1.5 3.5 3.5 0 2.89-3.14 5.74-7.9 10.05z"/></svg>`
	heartFilledSVG = `<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16" viewBox="0 0 24 24"><path fill="#2e3436" d="M12 21.35l-1.45-1.32C5.4 15.36 2 12.28 2 8.5 2 5.42 4.42 3 7.5 3c1.74 0 3.41.81 4.5 2.09C13.09 3.81 14.76 3 16.5 3 19.58 3 22 5.42 22 8.5c0 3.78-3.4 6.86-8.55 11.54L12 21.35z"/></svg>`
	devicesSVG     = `<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16" viewBox="0 0 16 16"><path fill="#2e3436" fill-rule="evenodd" d="M1 2h7.5a1 1 0 0 1 1 1v6a1 1 0 0 1-1 1H1a1 1 0 0 1-1-1V3a1 1 0 0 1 1-1zm.5 1.5v5H8v-5zM4 10h1.5v2.5H4zm-2 2.5h5.5V14H2zM11.5 3h3.5a1 1 0 0 1 1 1v11a1 1 0 0 1-1 1h-3.5a1 1 0 0 1-1-1V4a1 1 0 0 1 1-1zm.5 1.5v10h2.5v-10zm1.25 5.75a1 1 0 1 1 0 2 1 1 0 0 1 0-2zm0-3.85a.6.6 0 1 1 0 1.2.6.6 0 0 1 0-1.2z"/></svg>`
)

// ---------------------------------------------------------------------------
// lifecycle

func (a *App) waitReady() {
	select {
	case <-a.be.Ready():
		runOnMain(a.onReady)
	case <-a.be.Done():
		err := a.be.Err()
		runOnMain(func() {
			msg := "Player stopped."
			if err != nil {
				msg = "Player failed: " + err.Error()
			}
			a.login.setError(msg + "\n\nCheck the log. Delete the login with “spotify -reset-login” if authentication keeps failing.")
		})
	case <-a.ctx.Done():
	}
}

func (a *App) onReady() {
	a.root.SetVisibleChildName("main")
	a.async(func() (func(), error) {
		st, err := a.be.Status(a.ctx)
		if err != nil {
			return nil, err
		}
		return func() {
			a.applyStatus(st)
			a.refreshDevices()
			if a.StartURI != "" {
				a.play(a.StartURI, "")
			}
			if a.webAPIReady() {
				a.loadLibrary()
			} else {
				a.showSetup()
			}
		}, nil
	})
}

// loadLibrary fetches the profile, playlists and the number of liked songs
// for the sidebar and opens Home.
func (a *App) loadLibrary() {
	a.clearHistory()
	loading := &histEntry{title: "Home", nav: navHome, page: page{view: loadingView()}, transient: true}
	a.replaceView(loading)
	a.asyncCached(a.ctx, func(ctx context.Context) (func(), error) {
		var (
			user       *spotify.User
			pls        []spotify.Playlist
			liked      *spotify.Paging[spotify.SavedTrack]
			uerr, perr error
			lerr       error
			wg         sync.WaitGroup
		)
		wg.Go(func() { user, uerr = a.api.Me(ctx) })
		wg.Go(func() { pls, perr = a.api.MyPlaylists(ctx, maxPlaylists) })
		wg.Go(func() { liked, lerr = a.api.SavedTracks(ctx, 20, 0) })
		wg.Wait()
		for _, err := range []error{uerr, perr, lerr} {
			if errors.Is(err, webapi.ErrNotAuthorized) {
				return nil, err
			}
		}
		return func() {
			if uerr == nil {
				a.user = user
				a.side.setUser(user.DisplayName)
			} else {
				a.log.Warn("profile", "error", uerr)
			}
			if perr == nil {
				a.setPlaylists(pls)
			} else {
				a.log.Warn("playlists", "error", perr)
			}
			if lerr == nil {
				a.side.setLikedCount(liked.Total)
				a.latestLiked = make([]spotify.Track, 0, len(liked.Items))
				for _, it := range liked.Items {
					a.latestLiked = append(a.latestLiked, it.Track)
				}
			} else {
				a.log.Warn("liked songs", "error", lerr)
			}
			if a.current == loading {
				a.showHome()
			}
		}, nil
	}, a.showLoadError)
}

func (a *App) showSetup() {
	a.clearHistory()
	a.setup.reset()
	if a.web != nil {
		if m := a.web.Auth().MissingScopes(); len(m) > 0 {
			a.setup.setStatus("Connect again to grant spotify-go new permissions: "+strings.Join(m, ", ")+".", false)
		}
	}
	a.replaceView(&histEntry{title: "Web API Setup", nav: navSetup, page: page{view: ref(a.setup.root)}})
}

// connectWebAPI saves the client id and runs the OAuth flow.
func (a *App) connectWebAPI(clientID string) {
	clientID = strings.TrimSpace(clientID)
	if clientID == "" {
		a.setup.setStatus("Enter the Client ID of your Spotify app first.", true)
		return
	}
	a.cfg.WebAPIClientID = clientID
	if err := a.cfg.Save(); err != nil {
		a.log.Warn("save config", "error", err)
	}
	a.buildWebAPI(clientID)
	a.setup.setStatus("Waiting for you to approve access in the browser…", false)
	a.setup.busy(true)

	ctx, cancel := context.WithTimeout(a.ctx, 5*time.Minute)
	a.async(func() (func(), error) {
		defer cancel()
		err := a.web.Auth().Login(ctx, func(u string) {
			runOnMain(func() {
				a.setup.setLink(u)
				if a.AutoOpenBrowser {
					a.openURL(u)
				}
			})
		})
		if err == nil {
			// Another account may have logged in.
			if cerr := a.cache.Clear(); cerr != nil {
				a.log.Warn("clear api cache", "error", cerr)
			}
		}
		return func() {
			a.setup.busy(false)
			if err != nil {
				a.setup.setStatus("Login failed: "+err.Error(), true)
				return
			}
			a.loadLibrary()
		}, nil
	})
}

// ---------------------------------------------------------------------------
// background work and feedback

func (a *App) do(name string, fn func(ctx context.Context) error) {
	go func() {
		if err := fn(a.ctx); err != nil && !errors.Is(err, context.Canceled) {
			a.log.Error(name, "error", err)
			runOnMain(func() { a.showError(err) })
		}
	}()
}

func (a *App) showError(err error) {
	d := adw.NewAlertDialog("Something went wrong", err.Error())
	d.AddResponse("close", "Close")
	d.Present(&a.win.Widget)
	d.Unref()
}

// setSaved adds (save=true) or removes uri from the library. Every view
// showing the item reads the client's cache, so the current track list and
// the player bar are refreshed afterwards; done, if given, runs on the main
// thread with whether the change succeeded.
func (a *App) setSaved(uri string, save bool, done ...func(ok bool)) {
	a.do("library", func(ctx context.Context) error {
		err := a.api.SetSaved(ctx, uri, save)
		runOnMain(func() {
			for _, d := range done {
				d(err == nil)
			}
			a.refreshViews()
			a.bar.refreshLike()
		})
		return libraryError(err)
	})
}

// libraryError explains a library change that Spotify refused because the
// stored token predates a scope the app now asks for (following artists).
func libraryError(err error) error {
	if err != nil && errors.Is(err, webapi.ErrForbidden) && strings.Contains(err.Error(), "scope") {
		return errors.New("Spotify has not granted this permission to spotify-go yet. Open “Web API Setup” in the sidebar and connect again to allow it.")
	}
	return err
}

// savedFlag looks up whether uri is in the library; a failed lookup is
// logged and reads as "not saved".
func (a *App) savedFlag(ctx context.Context, uri string) bool {
	saved, err := a.api.Saved(ctx, []string{uri})
	if err != nil {
		a.log.Warn("library lookup", "uri", uri, "error", err)
	}
	return saved[uri]
}

func (a *App) toast(title string) {
	t := adw.NewToast(title)
	t.SetTimeout(2)
	a.toasts.AddToast(t)
}

// ---------------------------------------------------------------------------
// navigation

// async runs work in the background; the returned func is applied on the
// main thread. Errors are shown in a dialog.
func (a *App) async(work func() (func(), error)) {
	go func() {
		apply, err := work()
		runOnMain(func() { a.settle(apply, err, a.showLoadError) })
	}()
}

// asyncCached is async for loads through the Web API cache, which run until
// ctx ends. work runs on whatever is cached, however old, so its result
// shows at once; its failures go to failed. If any of that was out of date,
// work runs again on fresh data, and that result is applied as well when
// the data changed; if it fails, what is shown stays.
func (a *App) asyncCached(ctx context.Context, work func(ctx context.Context) (func(), error), failed func(error)) {
	go func() {
		stale, cached := apicache.Track(apicache.AllowStale(ctx))
		apply, err := work(stale)
		runOnMain(func() {
			a.settle(apply, err, failed)
			if err == nil && cached.Stale() {
				go a.revalidate(ctx, work, cached)
			}
		})
	}()
}

func (a *App) revalidate(ctx context.Context, work func(ctx context.Context) (func(), error), cached *apicache.Report) {
	fresh, report := apicache.Track(ctx)
	apply, err := work(fresh)
	if err == nil && !report.Differs(cached) {
		return
	}
	runOnMain(func() {
		a.settle(apply, err, func(err error) { a.log.Warn("refresh", "error", err) })
	})
}

// settle applies a background load's result on the main thread. Failures go
// to failed, except cancellations, which are dropped, and a rejected login,
// which opens the Web API setup.
func (a *App) settle(apply func(), err error, failed func(error)) {
	switch {
	case errors.Is(err, context.Canceled):
	case errors.Is(err, webapi.ErrNotAuthorized):
		a.log.Warn("web api login rejected", "error", err)
		a.showSetup()
	case err != nil:
		failed(err)
	case apply != nil:
		apply()
	}
}

func (a *App) showLoadError(err error) {
	a.log.Error("load", "error", err)
	a.showError(err)
}

// ref adds a reference for a histEntry to own, for views that live on
// after the entry is released.
func ref(w *gtk.Widget) *gtk.Widget {
	w.Ref()
	return w
}

// show opens a new page; the current one goes into the history.
func (a *App) show(title, nav string, v *gtk.Widget) *histEntry {
	if a.current != nil && a.current.transient {
		defer a.current.release()
	} else if a.current != nil {
		a.history = append(a.history, a.current)
		if len(a.history) > 30 {
			a.history[0].release()
			a.history = a.history[1:]
		}
	}
	e := &histEntry{title: title, nav: nav, page: page{view: v}}
	a.setView(e)
	return e
}

// replaceView swaps the current page for e without touching the history.
func (a *App) replaceView(e *histEntry) {
	old := a.current
	a.setView(e)
	if old != nil {
		old.release()
	}
}

func (a *App) setView(e *histEntry) {
	a.current = e
	a.currentList = e.list
	if e.view.Ptr == a.search.root.Ptr {
		a.currentList = a.search.tracks
	}
	a.side.setActive(e.nav)
	a.viewTitle.SetTitle(e.title)
	a.contentPage.SetTitle(e.title)
	a.content.SetChild(e.view)
	a.backBtn.SetVisible(len(a.history) > 0)
	// The page may have been away while the player moved on.
	a.refreshViews()
}

func (a *App) clearHistory() {
	for _, e := range a.history {
		e.release()
	}
	a.history = nil
}

func (a *App) back() {
	if len(a.history) == 0 {
		return
	}
	e := a.history[len(a.history)-1]
	a.history = a.history[:len(a.history)-1]
	a.replaceView(e)
}

// page is what a view builder hands back: the widget plus the track list
// to refresh on track changes and functions to run when it is discarded.
type page struct {
	view    *gtk.Widget
	list    *trackListView
	refresh func() // redraws the page for a change of player state
	cleanup []func()
}

func (p page) release() {
	for _, f := range p.cleanup {
		f()
	}
	p.view.Unref()
}

// showAsync displays a spinner, then swaps in the built page. load runs in
// the background, first on cached data (see asyncCached); the func it
// returns builds widgets on the main thread. The page is filled in even if
// the user has moved on, so going back shows it; its loads end when it is
// dropped from the history.
func (a *App) showAsync(title, nav string, load func(ctx context.Context) (func() page, error)) {
	e := a.show(title, nav, loadingView())
	ctx, cancel := context.WithCancel(a.ctx)
	e.cancel = cancel
	a.asyncCached(ctx, func(ctx context.Context) (func(), error) {
		build, err := load(ctx)
		if err != nil {
			return nil, err
		}
		return func() { a.fill(e, build) }, nil
	}, func(err error) {
		a.fill(e, func() page { return page{view: messageView("Failed: " + err.Error())} })
	})
}

// fill puts the page build makes in place of e's, which the new page's
// track list takes the user's filter and sort over from.
func (a *App) fill(e *histEntry, build func() page) {
	if e.released {
		return
	}
	old, p := e.page, build()
	if old.list != nil && p.list != nil {
		p.list.adopt(old.list)
	}
	e.page = p
	if a.current == e {
		a.setView(e)
	}
	old.release()
}

func (a *App) showSearch() {
	if a.current != nil && a.current.view.Ptr == a.search.root.Ptr {
		return
	}
	a.show("Search", "", ref(a.search.root))
}

// likedURI is the user's Liked Songs as a player context.
func (a *App) likedURI() string {
	id := a.userID()
	if id == "" {
		return ""
	}
	return "spotify:user:" + id + ":collection"
}

func (a *App) showLiked() {
	a.showAsync("Liked Songs", navLiked, func(ctx context.Context) (func() page, error) {
		tracks, err := a.api.AllSavedTracks(ctx, 1000)
		if err != nil && len(tracks) == 0 {
			return nil, err
		}
		contextURI := a.likedURI()
		owner := ""
		if a.user != nil {
			owner = a.user.DisplayName
		}
		return func() page {
			h := header{kind: "Playlist", title: "Liked Songs", sub: escape(owner), art: a.likedArt(tracks, 160), sortable: "Recently added"}
			p := a.newTrackPage(h, contextURI, tracks, true)
			p.list.allSaved()
			return p.page()
		}, nil
	})
}

func (a *App) showAlbums() {
	a.showAsync("Albums", navAlbums, func(ctx context.Context) (func() page, error) {
		albums, err := a.api.SavedAlbums(ctx, 500)
		if err != nil && len(albums) == 0 {
			return nil, err
		}
		return func() page { return a.newGrid(a.albumCards(albums)) }, nil
	})
}

func (a *App) showArtists() {
	a.showAsync("Artists", navArtists, func(ctx context.Context) (func() page, error) {
		artists, err := a.api.FollowedArtists(ctx)
		if err != nil && len(artists) == 0 {
			return nil, err
		}
		return func() page { return a.newGrid(a.artistCards(artists)) }, nil
	})
}

func (a *App) showAlbum(al spotify.Album) {
	a.showAsync(al.Name, "", func(ctx context.Context) (func() page, error) {
		full := &al
		if len(al.Images) == 0 || al.TotalTracks == 0 {
			if f, err := a.api.Album(ctx, al.ID); err == nil {
				full = f
			}
		}
		tracks, err := a.api.AlbumTracks(ctx, full)
		if err != nil && len(tracks) == 0 {
			return nil, err
		}
		year := ""
		if len(full.ReleaseDate) >= 4 {
			year = " · " + full.ReleaseDate[:4]
		}
		saved := a.savedFlag(ctx, full.URI)
		return func() page {
			h := header{
				kind:  "Album",
				title: full.Name, sub: artistsMarkup("", full.Artists, year),
				cover: spotify.SmallestImage(full.Images, 300),
				extra: []*gtk.Widget{&a.newLikeButton(full.URI, saved).Widget},
			}
			return a.newTrackPage(h, full.URI, tracks, false).page()
		}, nil
	})
}

func (a *App) showArtist(ar spotify.Artist) {
	a.showAsync(ar.Name, "", func(ctx context.Context) (func() page, error) {
		if len(ar.Images) == 0 {
			// Artists linked from tracks carry no images.
			if full, err := a.api.Artist(ctx, ar.ID); err == nil {
				ar = *full
			}
		}
		// The pager is cached per artist: revisiting shows what was
		// already loaded without new requests.
		pager := a.api.ArtistTopTracks(ar)
		top := pager.Loaded()
		var topErr error
		if len(top) == 0 && !pager.Done() {
			top, topErr = pager.Next(ctx, 10)
		}
		albums, err := a.api.ArtistAlbums(ctx, ar)
		if err != nil && len(albums) == 0 && topErr != nil {
			return nil, err
		}
		if err != nil {
			a.log.Warn("artist albums", "artist", ar.Name, "error", err)
		}
		if topErr != nil {
			a.log.Warn("artist top tracks", "artist", ar.Name, "error", topErr)
		}
		saved := a.savedFlag(ctx, ar.URI)
		return func() page { return a.artistPage(ar, top, topErr, pager, albums, err, saved) }, nil
	})
}

func (a *App) artistPage(ar spotify.Artist, top []spotify.Track, topErr error, pager *spotify.TopTracks, albums []spotify.Album, albumsErr error, saved bool) page {
	var cleanup []func()

	av := newAvatar(a.tex, 128, ar.Name)
	av.set(ar.Name, spotify.SmallestImage(ar.Images, 300))
	releases := fmt.Sprintf("%d releases", len(albums))
	if len(albums) == 0 && albumsErr != nil {
		releases = "Discography unavailable"
	}
	buttons := hbox(8,
		&button("Play", "media-playback-start-symbolic", func() { a.playArtist(ar) }, "pill", "suggested-action").Widget,
		// Artist radio is a Spotify "station" context: the artist's songs
		// mixed with suggestions from similar artists.
		&button("Artist Radio", "", func() { a.showArtistRadio(ar) }, "pill").Widget,
		&a.newLikeButton(ar.URI, saved).Widget,
	)
	info := vbox(6, &label(ar.Name, "title-1").Widget, &label(releases, "dim-label").Widget, &buttons.Widget)
	info.SetValign(gtk.AlignCenterValue)
	info.SetMarginStart(12)
	head := hbox(12, av.widget(), &info.Widget)
	head.AddCssClass("page-header")

	stack := adw.NewViewStack()
	stack.SetVexpand(true)

	var popular *trackListView
	var popularView *gtk.Widget
	if topErr != nil && len(top) == 0 {
		popularView = messageView("Popular songs unavailable: " + topErr.Error())
	} else {
		popular = a.newTrackList(ar.URI, top, true)
		popular.endless(func(ctx context.Context) ([]spotify.Track, error) { return pager.Next(ctx, 10) }, pager.Done)
		popularView = popular.root
		cleanup = append(cleanup, popular.release)
	}
	stack.AddTitledWithIcon(popularView, "popular", "Popular Songs", "starred-symbolic")
	popularView.Unref()

	var disco *gtk.Widget
	if len(albums) == 0 && albumsErr != nil {
		disco = messageView("Discography unavailable: " + albumsErr.Error())
	} else {
		g := a.newGrid(a.albumCards(albums))
		disco = g.view
		cleanup = append(cleanup, g.cleanup...)
	}
	stack.AddTitledWithIcon(disco, "discography", "Discography", "media-optical-cd-audio-symbolic")
	disco.Unref()

	switcher := adw.NewViewSwitcher()
	switcher.SetStack(stack)
	switcher.SetPolicy(adw.ViewSwitcherPolicyWideValue)
	switcher.SetHalign(gtk.AlignStartValue)
	switcher.AddCssClass("page-switcher")

	root := vbox(0, &head.Widget, &switcher.Widget, &stack.Widget)
	return page{view: &root.Widget, list: popular, cleanup: cleanup}
}

// showArtistRadio opens the artist's radio station: their songs mixed with
// suggestions from similar artists, and starts playing it.
func (a *App) showArtistRadio(ar spotify.Artist) {
	a.showContext("Radio", ar.Name+" Radio", station.ArtistRadioURI(ar.ID), ar,
		artistsMarkup("Songs by ", []spotify.Artist{ar}, " and similar artists"))
}

// playArtist opens the list of what "play artist" plays and starts it.
func (a *App) playArtist(ar spotify.Artist) {
	a.showContext("Artist", ar.Name, ar.URI, ar, artistsMarkup("Songs by ", []spotify.Artist{ar}, ""))
}

// showContext shows an endless list of a player context (station, artist)
// resolved the way the player sees it, and starts playback from its first
// track as soon as the list is up. Rows play the context from that track.
func (a *App) showContext(kind, title, uri string, ar spotify.Artist, sub string) {
	a.showAsync(title, "", func(ctx context.Context) (func() page, error) {
		pager := a.radio.Open(uri)
		tracks, err := pager.Next(ctx, 30)
		if err != nil {
			return nil, err
		}
		cover := spotify.SmallestImage(ar.Images, 300)
		if cover == "" && len(tracks) > 0 {
			cover = spotify.SmallestImage(tracks[0].Album.Images, 300)
		}
		return func() page {
			v := a.newTrackPage(header{kind: kind, title: title, sub: sub, cover: cover}, uri, tracks, true)
			v.list.endless(func(ctx context.Context) ([]spotify.Track, error) { return pager.Next(ctx, 30) }, pager.Done)
			if len(tracks) > 0 {
				a.play(uri, tracks[0].URI)
			}
			return v.page()
		}, nil
	})
}

func (a *App) showPlaylist(pl spotify.Playlist) {
	a.showAsync(pl.Name, navPlaylist+pl.ID, func(ctx context.Context) (func() page, error) {
		tracks, err := a.api.PlaylistTracks(ctx, pl.ID, 2000)
		if err != nil && len(tracks) == 0 {
			return nil, err
		}
		sub := "By " + pl.Owner.DisplayName
		if pl.Description != "" {
			sub += " · " + pl.Description
		}
		owned := pl.OwnedBy(a.userID())
		followed := !owned && a.savedFlag(ctx, pl.URI)
		return func() page {
			h := header{kind: "Playlist", title: pl.Name, sub: escape(sub), cover: spotify.SmallestImage(pl.Images, 300), sortable: "Custom order"}
			if !owned {
				h.extra = []*gtk.Widget{&a.newFollowButton(pl, followed).Widget}
			}
			p := a.newTrackPage(h, pl.URI, tracks, true)
			if pl.EditableBy(a.userID()) {
				p.list.remove = &trackAction{label: "Remove from This Playlist", do: func(t spotify.Track) {
					a.removeFromPlaylist(pl, t, func() { p.list.dropURI(t.URI) })
				}}
			}
			return p.page()
		}, nil
	})
}

// artistsMarkup is Pango markup for "[prefix]Artist, Artist[suffix]" with
// each artist name a link to its page (see onArtistLink).
func artistsMarkup(prefix string, artists []spotify.Artist, suffix string) string {
	var sb strings.Builder
	sb.WriteString(escape(prefix))
	for i, ar := range artists {
		if i > 0 {
			sb.WriteString(", ")
		}
		if ar.ID == "" {
			sb.WriteString(escape(ar.Name))
			continue
		}
		fmt.Fprintf(&sb, `<a href="spotify:artist:%s">%s</a>`, escape(ar.ID), escape(ar.Name))
	}
	sb.WriteString(escape(suffix))
	return sb.String()
}

// artistLabel is a label whose artist links open the artist page.
func (a *App) artistLabel(classes ...string) *artistLine {
	l := &artistLine{label: label("", classes...)}
	l.label.AddCssClass("artist-links")
	onLink(l.label, func(uri string) {
		id, ok := strings.CutPrefix(uri, "spotify:artist:")
		if !ok {
			return
		}
		for _, ar := range l.artists {
			if ar.ID == id {
				a.showArtist(ar)
				return
			}
		}
		a.showArtist(spotify.Artist{ID: id})
	})
	return l
}

type artistLine struct {
	label   *gtk.Label
	artists []spotify.Artist
}

func (l *artistLine) set(prefix string, artists []spotify.Artist, suffix string) {
	l.artists = artists
	l.label.SetMarkup(artistsMarkup(prefix, artists, suffix))
}

func (l *artistLine) setText(text string) {
	l.artists = nil
	l.label.SetText(text)
}
