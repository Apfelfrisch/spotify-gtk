package spotify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"testing"
)

type fakeDoer struct {
	calls []string
	resp  func(method, path string, q url.Values) (any, error)
}

func (f *fakeDoer) WebAPI(_ context.Context, method, path string, q url.Values) (json.RawMessage, error) {
	f.calls = append(f.calls, method+" "+path+"?"+q.Encode())
	v, err := f.resp(method, path, q)
	if err != nil {
		return nil, err
	}
	if v == nil {
		return nil, nil
	}
	return json.Marshal(v)
}

func TestAllSavedTracksPages(t *testing.T) {
	d := &fakeDoer{resp: func(_, path string, q url.Values) (any, error) {
		off := q.Get("offset")
		page := Paging[SavedTrack]{}
		switch off {
		case "0":
			for i := 0; i < 50; i++ {
				page.Items = append(page.Items, SavedTrack{Track: Track{URI: fmt.Sprintf("t%d", i)}})
			}
			page.Next = "more"
		case "50":
			page.Items = []SavedTrack{{Track: Track{URI: "t50"}}}
		default:
			return nil, errors.New("unexpected offset " + off)
		}
		return page, nil
	}}
	c := New(d)
	tracks, err := c.AllSavedTracks(context.Background(), 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(tracks) != 51 || tracks[50].URI != "t50" {
		t.Fatalf("got %d tracks", len(tracks))
	}
	if len(d.calls) != 2 {
		t.Fatalf("expected 2 calls, got %v", d.calls)
	}
}

func TestPlaylistTracksSkipsLocalAndNil(t *testing.T) {
	d := &fakeDoer{resp: func(_, path string, q url.Values) (any, error) {
		if path != "v1/playlists/p1/items" {
			return nil, errors.New("wrong path " + path)
		}
		return Paging[PlaylistItem]{Items: []PlaylistItem{
			{Item: &Track{URI: "spotify:track:a"}},
			{IsLocal: true, Item: &Track{URI: "spotify:local:x"}},
			{Item: nil},
			{Track: &Track{URI: "spotify:track:old"}}, // deprecated field still honoured
			{Item: &Track{URI: ""}},
			{Item: &Track{URI: "spotify:track:b"}},
		}}, nil
	}}
	tracks, err := New(d).PlaylistTracks(context.Background(), "p1", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(tracks) != 3 || tracks[2].URI != "spotify:track:b" {
		t.Fatalf("got %v", tracks)
	}
}

func TestAlbumTracksFillsAlbum(t *testing.T) {
	d := &fakeDoer{resp: func(_, path string, q url.Values) (any, error) {
		return Paging[Track]{Items: []Track{{URI: "x", Name: "One"}}}, nil
	}}
	al := &Album{ID: "al", Name: "The Album", Images: []Image{{URL: "u", Width: 300}}}
	tracks, err := New(d).AlbumTracks(context.Background(), al)
	if err != nil {
		t.Fatal(err)
	}
	if tracks[0].Album.Name != "The Album" || len(tracks[0].Album.Images) != 1 {
		t.Fatalf("album not filled: %#v", tracks[0].Album)
	}
}

func TestSetSavedUsesLibraryEndpoint(t *testing.T) {
	d := &fakeDoer{resp: func(method, path string, q url.Values) (any, error) {
		if path == "v1/me/library" && method == "DELETE" && q.Get("uris") == "spotify:track:abc" {
			return nil, nil
		}
		return nil, errors.New("unexpected " + method + " " + path)
	}}
	if err := New(d).SetSaved(context.Background(), "spotify:track:abc", false); err != nil {
		t.Fatal(err)
	}
}

func TestSearchPagesAndDropsNullPlaylists(t *testing.T) {
	d := &fakeDoer{resp: func(_, path string, q url.Values) (any, error) {
		if q.Get("type") != "track,album,artist,playlist" || q.Get("limit") != "10" {
			return nil, errors.New("bad params " + q.Encode())
		}
		switch q.Get("offset") {
		case "0":
			return map[string]any{
				"tracks":    map[string]any{"items": []any{map[string]any{"uri": "t1"}}, "next": "x"},
				"playlists": map[string]any{"items": []any{nil, map[string]any{"id": "p", "name": "P"}}},
			}, nil
		case "10":
			return map[string]any{
				"tracks": map[string]any{"items": []any{map[string]any{"uri": "t2"}}},
			}, nil
		}
		return nil, errors.New("unexpected offset")
	}}
	res, err := New(d).Search(context.Background(), "q", 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Tracks.Items) != 2 || len(res.Playlists.Items) != 1 || res.Playlists.Items[0].ID != "p" {
		t.Fatalf("tracks %v playlists %#v", res.Tracks.Items, res.Playlists.Items)
	}
	if len(d.calls) != 2 {
		t.Fatalf("expected 2 pages, got %v", d.calls)
	}
}

func TestImagePickers(t *testing.T) {
	imgs := []Image{{URL: "640", Width: 640}, {URL: "64", Width: 64}, {URL: "300", Width: 300}}
	if got := SmallestImage(imgs, 100); got != "300" {
		t.Fatalf("SmallestImage(100) = %s", got)
	}
	if got := SmallestImage(imgs, 64); got != "64" {
		t.Fatalf("SmallestImage(64) = %s", got)
	}
	if got := SmallestImage(imgs, 1000); got != "640" {
		t.Fatalf("SmallestImage(1000) = %s", got)
	}
	if got := LargestImage(imgs); got != "640" {
		t.Fatalf("LargestImage = %s", got)
	}
	if SmallestImage(nil, 10) != "" {
		t.Fatal("empty should give empty")
	}
	if ArtistNames([]Artist{{Name: "A"}, {Name: "B"}}) != "A, B" {
		t.Fatal("ArtistNames")
	}
}

func TestArtistAlbumsRemembersPageSizeAndCaches(t *testing.T) {
	d := &fakeDoer{resp: func(_, path string, q url.Values) (any, error) {
		if q.Get("limit") != "10" {
			return nil, errors.New("400 Invalid limit")
		}
		return Paging[Album]{Items: []Album{{ID: "a1", Name: "One"}}}, nil
	}}
	c := New(d)
	ar := Artist{ID: "x", Name: "X"}
	albums, err := c.ArtistAlbums(context.Background(), ar)
	if err != nil || len(albums) != 1 {
		t.Fatalf("got %v, %v", albums, err)
	}
	if len(d.calls) != 3 {
		t.Fatalf("expected 50, 20, 10 to be tried, got %v", d.calls)
	}
	// A different artist starts at the accepted size right away.
	if _, err := c.ArtistAlbums(context.Background(), Artist{ID: "y", Name: "Y"}); err != nil {
		t.Fatal(err)
	}
	if len(d.calls) != 4 {
		t.Fatalf("expected one more call, got %v", d.calls)
	}
	// The first artist is served from the cache.
	if _, err := c.ArtistAlbums(context.Background(), ar); err != nil || len(d.calls) != 4 {
		t.Fatalf("expected cached result, got %v calls, err %v", d.calls, err)
	}
}

func TestArtistAlbumsFallsBackToSearch(t *testing.T) {
	quota := errors.New("too many requests (retry after 22h)")
	d := &fakeDoer{resp: func(_, path string, q url.Values) (any, error) {
		switch path {
		case "v1/artists/x/albums":
			return nil, quota
		case "v1/search":
			if q.Get("type") != "album" || q.Get("q") != `artist:"X"` {
				return nil, fmt.Errorf("unexpected query %v", q)
			}
			if q.Get("offset") != "0" {
				return SearchResult{}, nil
			}
			return SearchResult{Albums: Paging[Album]{Items: []Album{
				{ID: "old", Name: "Old", AlbumType: "album", ReleaseDate: "1999-01-01", Artists: []Artist{{ID: "x"}}},
				{ID: "other", Name: "Tribute", AlbumType: "album", ReleaseDate: "2020-01-01", Artists: []Artist{{ID: "z"}}},
				{ID: "comp", Name: "Comp", AlbumType: "compilation", ReleaseDate: "2021-01-01", Artists: []Artist{{ID: "x"}}},
				{ID: "new", Name: "New", AlbumType: "single", ReleaseDate: "2024-01-01", Artists: []Artist{{ID: "x"}}},
				{ID: "new", Name: "New", AlbumType: "single", ReleaseDate: "2024-01-01", Artists: []Artist{{ID: "x"}}},
			}}}, nil
		}
		return nil, errors.New("unexpected path " + path)
	}}
	c := New(d)
	albums, err := c.ArtistAlbums(context.Background(), Artist{ID: "x", Name: "X"})
	if !errors.Is(err, quota) {
		t.Fatalf("expected the endpoint error to be reported, got %v", err)
	}
	if len(albums) != 2 || albums[0].ID != "new" || albums[1].ID != "old" {
		t.Fatalf("got %+v", albums)
	}
	// Cached: no further requests, and no error the second time.
	n := len(d.calls)
	if _, err := c.ArtistAlbums(context.Background(), Artist{ID: "x", Name: "X"}); err != nil || len(d.calls) != n {
		t.Fatalf("expected cached result, got err %v, calls %v", err, d.calls)
	}
}

func TestDedupeAlbumsDropsRegionalEditions(t *testing.T) {
	in := []Album{
		{ID: "a", Name: "Everybody Scream", AlbumType: "album", TotalTracks: 12},
		{ID: "b", Name: "Everybody Scream", AlbumType: "single", TotalTracks: 1},
		{ID: "c", Name: "Everybody Scream", AlbumType: "album", TotalTracks: 12},
		{ID: "d", Name: "everybody scream ", AlbumType: "album", TotalTracks: 12},
		{ID: "e", Name: "Everybody Scream (Chamber Version)", AlbumType: "album", TotalTracks: 16},
		{ID: "a", Name: "Everybody Scream", AlbumType: "album", TotalTracks: 12},
	}
	got := dedupeAlbums(in)
	if len(got) != 3 || got[0].ID != "a" || got[1].ID != "b" || got[2].ID != "e" {
		t.Fatalf("got %+v", got)
	}
}

func TestArtistTopTracksCachedPerArtist(t *testing.T) {
	d := &fakeDoer{resp: func(_, path string, q url.Values) (any, error) {
		if q.Get("offset") != "0" {
			return SearchResult{}, nil
		}
		return SearchResult{Tracks: Paging[Track]{Items: []Track{
			{ID: "t1", Name: "One", Artists: []Artist{{ID: "x"}}},
			{ID: "t2", Name: "Two", Artists: []Artist{{ID: "x"}}},
		}}}, nil
	}}
	c := New(d)
	ar := Artist{ID: "x", Name: "X"}
	p := c.ArtistTopTracks(ar)
	if got := p.Loaded(); len(got) != 0 {
		t.Fatalf("fresh pager should be empty, got %v", got)
	}
	first, err := p.Next(context.Background(), 10)
	if err != nil || len(first) != 2 {
		t.Fatalf("got %v, %v", first, err)
	}
	n := len(d.calls)
	again := c.ArtistTopTracks(ar)
	if again != p {
		t.Fatal("expected the cached pager")
	}
	if got := again.Loaded(); len(got) != 2 || got[0].ID != "t1" || len(d.calls) != n {
		t.Fatalf("expected loaded tracks without requests, got %v, calls %v", got, d.calls)
	}
	if c.ArtistTopTracks(Artist{ID: "y"}) == p {
		t.Fatal("different artist must get its own pager")
	}
}

func TestLibraryListsCachedUntilSetSaved(t *testing.T) {
	d := &fakeDoer{resp: func(method, path string, q url.Values) (any, error) {
		switch path {
		case "v1/me/albums":
			return Paging[SavedAlbum]{Items: []SavedAlbum{{Album: Album{ID: "a1"}}}}, nil
		case "v1/me/library":
			return nil, nil
		}
		return nil, errors.New("unexpected path " + path)
	}}
	c := New(d)
	ctx := context.Background()
	first, err := c.SavedAlbums(ctx, 500)
	if err != nil || len(first) != 1 {
		t.Fatalf("got %v, %v", first, err)
	}
	first[0].ID = "mutated"
	again, _ := c.SavedAlbums(ctx, 500)
	if len(d.calls) != 1 || again[0].ID != "a1" {
		t.Fatalf("expected cached copy, calls %v, got %+v", d.calls, again)
	}
	// Following an artist leaves the albums cache alone.
	if err := c.SetSaved(ctx, "spotify:artist:x", true); err != nil {
		t.Fatal(err)
	}
	c.SavedAlbums(ctx, 500)
	if len(d.calls) != 2 {
		t.Fatalf("albums should still be cached, calls %v", d.calls)
	}
	// Saving an album invalidates it.
	if err := c.SetSaved(ctx, "spotify:album:y", true); err != nil {
		t.Fatal(err)
	}
	c.SavedAlbums(ctx, 500)
	if len(d.calls) != 4 {
		t.Fatalf("expected a refetch after saving an album, calls %v", d.calls)
	}
}

func TestListCacheSkipsPartialResults(t *testing.T) {
	fail := true
	d := &fakeDoer{resp: func(method, path string, q url.Values) (any, error) {
		if fail {
			return nil, errors.New("boom")
		}
		return Paging[Playlist]{Items: []Playlist{{ID: "p1"}}}, nil
	}}
	c := New(d)
	if _, err := c.MyPlaylists(context.Background(), 200); err == nil {
		t.Fatal("expected error")
	}
	fail = false
	pls, err := c.MyPlaylists(context.Background(), 200)
	if err != nil || len(pls) != 1 {
		t.Fatalf("expected a fresh fetch after the failure, got %v, %v", pls, err)
	}
}

func TestSavedCachesFlagsAndFollowsSetSaved(t *testing.T) {
	contains := 0
	d := &fakeDoer{resp: func(method, path string, q url.Values) (any, error) {
		switch path {
		case "v1/me/library/contains":
			contains++
			if q.Get("uris") != "spotify:track:a,spotify:track:b" {
				return nil, errors.New("unexpected uris " + q.Get("uris"))
			}
			return []bool{true, false}, nil
		case "v1/me/library":
			return nil, nil
		case "v1/me/tracks":
			return Paging[SavedTrack]{Items: []SavedTrack{{Track: Track{URI: "spotify:track:c"}}}}, nil
		}
		return nil, errors.New("unexpected " + method + " " + path)
	}}
	c := New(d)
	ctx := context.Background()
	got, err := c.Saved(ctx, []string{"spotify:track:a", "spotify:track:b", "spotify:track:a"})
	if err != nil {
		t.Fatal(err)
	}
	if !got["spotify:track:a"] || got["spotify:track:b"] {
		t.Fatalf("flags: %v", got)
	}
	if _, err := c.Saved(ctx, []string{"spotify:track:b"}); err != nil {
		t.Fatal(err)
	}
	if contains != 1 {
		t.Fatalf("contains called %d times, want 1", contains)
	}
	if saved, known := c.SavedCached("spotify:track:b"); saved || !known {
		t.Fatalf("cached b: saved=%v known=%v", saved, known)
	}
	if err := c.SetSaved(ctx, "spotify:track:b", true); err != nil {
		t.Fatal(err)
	}
	if saved, _ := c.SavedCached("spotify:track:b"); !saved {
		t.Fatal("SetSaved did not update the cache")
	}
	if _, known := c.SavedCached("spotify:track:c"); known {
		t.Fatal("c known before any lookup")
	}
	if _, err := c.AllSavedTracks(ctx, 0); err != nil {
		t.Fatal(err)
	}
	if saved, known := c.SavedCached("spotify:track:c"); !saved || !known {
		t.Fatal("AllSavedTracks did not seed the cache")
	}
}
