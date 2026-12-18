package ui

import (
	"context"
	"fmt"
	"slices"

	"github.com/nils/spotify/internal/spotify"
)

// maxPlaylists caps how many library playlists are loaded.
const maxPlaylists = 200

func (a *App) userID() string {
	if a.user == nil {
		return ""
	}
	return a.user.ID
}

// setPlaylists replaces the playlists in the user's library.
func (a *App) setPlaylists(pls []spotify.Playlist) {
	a.playlists = pls
	a.side.renderPlaylists()
}

// reloadPlaylists fetches the library playlists again, after the library
// changed.
func (a *App) reloadPlaylists() {
	a.async(func() (func(), error) {
		pls, err := a.api.MyPlaylists(a.ctx, maxPlaylists)
		if err != nil {
			return nil, err
		}
		return func() { a.setPlaylists(pls) }, nil
	})
}

// editablePlaylists are the library playlists tracks can be added to.
func (a *App) editablePlaylists() []spotify.Playlist {
	id := a.userID()
	return slices.DeleteFunc(slices.Clone(a.playlists), func(pl spotify.Playlist) bool { return !pl.EditableBy(id) })
}

func (a *App) addToPlaylist(pl spotify.Playlist, t spotify.Track) {
	a.do("add to playlist", func(ctx context.Context) error {
		if err := a.api.AddToPlaylist(ctx, pl.ID, []string{t.URI}); err != nil {
			return libraryError(err)
		}
		runOnMain(func() { a.toast(fmt.Sprintf("Added “%s” to %s", t.Name, pl.Name)) })
		return nil
	})
}

// removeFromPlaylist takes every occurrence of t out of pl; done runs on the
// main thread once it is gone.
func (a *App) removeFromPlaylist(pl spotify.Playlist, t spotify.Track, done func()) {
	a.do("remove from playlist", func(ctx context.Context) error {
		if err := a.api.RemoveFromPlaylist(ctx, pl.ID, []string{t.URI}); err != nil {
			return libraryError(err)
		}
		runOnMain(func() {
			done()
			a.toast(fmt.Sprintf("Removed “%s” from %s", t.Name, pl.Name))
		})
		return nil
	})
}

// followPlaylist adds pl to the library or takes it out (unfollows it).
func (a *App) followPlaylist(pl spotify.Playlist, follow bool, done func(ok bool)) {
	a.setSaved(pl.URI, follow, func(ok bool) {
		if ok {
			a.reloadPlaylists()
		}
		done(ok)
	})
}
