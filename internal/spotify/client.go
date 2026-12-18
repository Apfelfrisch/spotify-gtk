package spotify

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// Doer performs a Web API request and returns the JSON body.
type Doer interface {
	WebAPI(ctx context.Context, method, path string, query url.Values) (json.RawMessage, error)
}

// Client wraps a Doer with typed endpoints.
type Client struct {
	d Doer

	mu           sync.Mutex
	lists        map[string]any        // session cache of list results, see memoList
	artistAlbums map[string][]Album    // by artist id, see ArtistAlbums
	topTracks    map[string]*TopTracks // by artist id, see ArtistTopTracks
	saved        map[string]bool       // library membership by uri, see Saved
	albumPage    int                   // index into albumPageSizes accepted last time
}

func New(d Doer) *Client {
	return &Client{d: d, lists: map[string]any{}, artistAlbums: map[string][]Album{}, topTracks: map[string]*TopTracks{}, saved: map[string]bool{}}
}

// memoList serves the list under key from the session cache, filling it
// with fill on a miss. Only complete results (no error) are cached; callers
// get their own copy. Library edits invalidate related keys, see SetSaved.
func memoList[T any](c *Client, key string, fill func() ([]T, error)) ([]T, error) {
	c.mu.Lock()
	v, ok := c.lists[key]
	c.mu.Unlock()
	if ok {
		return append([]T(nil), v.([]T)...), nil
	}
	out, err := fill()
	if err != nil {
		return out, err
	}
	c.mu.Lock()
	c.lists[key] = out
	c.mu.Unlock()
	return append([]T(nil), out...), nil
}

// forget drops every cached list whose key starts with prefix.
func (c *Client) forget(prefix string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for k := range c.lists {
		if strings.HasPrefix(k, prefix) {
			delete(c.lists, k)
		}
	}
}

func (c *Client) get(ctx context.Context, path string, q url.Values, out any) error {
	body, err := c.d.WebAPI(ctx, "GET", path, q)
	if err != nil {
		return fmt.Errorf("GET %s: %w", path, err)
	}
	if out == nil || len(body) == 0 {
		return nil
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("GET %s: decode: %w", path, err)
	}
	return nil
}

func paging(limit, offset int) url.Values {
	q := url.Values{}
	q.Set("limit", strconv.Itoa(limit))
	q.Set("offset", strconv.Itoa(offset))
	return q
}

// Me returns the current user's profile.
func (c *Client) Me(ctx context.Context) (*User, error) {
	var u User
	if err := c.get(ctx, "v1/me", nil, &u); err != nil {
		return nil, err
	}
	return &u, nil
}

// Search queries tracks, albums, artists and playlists. Since February 2026
// the endpoint caps limit at 10, so several pages are fetched to reach want.
func (c *Client) Search(ctx context.Context, query string, want int) (*SearchResult, error) {
	const pageSize = 10
	var out SearchResult
	for offset := 0; offset < want; offset += pageSize {
		q := url.Values{}
		q.Set("q", query)
		q.Set("type", "track,album,artist,playlist")
		q.Set("limit", strconv.Itoa(pageSize))
		q.Set("offset", strconv.Itoa(offset))
		var res SearchResult
		if err := c.get(ctx, "v1/search", q, &res); err != nil {
			if offset > 0 {
				break // keep what we have
			}
			return nil, err
		}
		out.Tracks.Items = append(out.Tracks.Items, res.Tracks.Items...)
		out.Albums.Items = append(out.Albums.Items, res.Albums.Items...)
		out.Artists.Items = append(out.Artists.Items, res.Artists.Items...)
		out.Playlists.Items = append(out.Playlists.Items, res.Playlists.Items...)
		if res.Tracks.Next == "" && res.Albums.Next == "" && res.Artists.Next == "" && res.Playlists.Next == "" {
			break
		}
	}
	// Spotify may return null entries in playlists.items.
	out.Playlists.Items = compact(out.Playlists.Items, func(p Playlist) bool { return p.ID != "" })
	return &out, nil
}

func compact[T any](in []T, keep func(T) bool) []T {
	out := in[:0]
	for _, v := range in {
		if keep(v) {
			out = append(out, v)
		}
	}
	return out
}

// SavedTracks returns one page of liked songs and notes them as saved.
func (c *Client) SavedTracks(ctx context.Context, limit, offset int) (*Paging[SavedTrack], error) {
	var p Paging[SavedTrack]
	if err := c.get(ctx, "v1/me/tracks", paging(limit, offset), &p); err != nil {
		return nil, err
	}
	c.mu.Lock()
	for _, it := range p.Items {
		c.saved[it.Track.URI] = true
	}
	c.mu.Unlock()
	return &p, nil
}

// AllSavedTracks pages through liked songs up to max items (0 = all).
// Cached for the session.
func (c *Client) AllSavedTracks(ctx context.Context, max int) ([]Track, error) {
	return memoList(c, "liked:"+strconv.Itoa(max), func() ([]Track, error) {
		var out []Track
		for offset := 0; ; offset += 50 {
			p, err := c.SavedTracks(ctx, 50, offset)
			if err != nil {
				return out, err
			}
			for _, it := range p.Items {
				out = append(out, it.Track)
			}
			if p.Next == "" || len(p.Items) == 0 || (max > 0 && len(out) >= max) {
				break
			}
		}
		return out, nil
	})
}

// SavedAlbums pages through the user's saved albums. Cached for the session.
func (c *Client) SavedAlbums(ctx context.Context, max int) ([]Album, error) {
	return memoList(c, "albums:"+strconv.Itoa(max), func() ([]Album, error) {
		var out []Album
		for offset := 0; ; offset += 50 {
			var p Paging[SavedAlbum]
			if err := c.get(ctx, "v1/me/albums", paging(50, offset), &p); err != nil {
				return out, err
			}
			for _, it := range p.Items {
				out = append(out, it.Album)
			}
			if p.Next == "" || len(p.Items) == 0 || (max > 0 && len(out) >= max) {
				break
			}
		}
		return out, nil
	})
}

// MyPlaylists returns the user's playlists (owned and followed). Cached
// for the session.
func (c *Client) MyPlaylists(ctx context.Context, max int) ([]Playlist, error) {
	return memoList(c, "playlists:"+strconv.Itoa(max), func() ([]Playlist, error) {
		var out []Playlist
		for offset := 0; ; offset += 50 {
			var p Paging[Playlist]
			if err := c.get(ctx, "v1/me/playlists", paging(50, offset), &p); err != nil {
				return out, err
			}
			out = append(out, compact(p.Items, func(p Playlist) bool { return p.ID != "" })...)
			if p.Next == "" || len(p.Items) == 0 || (max > 0 && len(out) >= max) {
				break
			}
		}
		return out, nil
	})
}

// Playlist fetches playlist metadata.
func (c *Client) Playlist(ctx context.Context, id string) (*Playlist, error) {
	var p Playlist
	q := url.Values{}
	q.Set("fields", "id,uri,name,description,images,owner,items.total")
	if err := c.get(ctx, "v1/playlists/"+id, q, &p); err != nil {
		return nil, err
	}
	return &p, nil
}

// PlaylistTracks pages through a playlist's items. Since February 2026 the
// endpoint is /items and track details are only returned for playlists the
// user owns or collaborates on. Cached for the session.
func (c *Client) PlaylistTracks(ctx context.Context, id string, max int) ([]Track, error) {
	return memoList(c, "playlist:"+id+":"+strconv.Itoa(max), func() ([]Track, error) {
		var out []Track
		for offset := 0; ; offset += 50 {
			var p Paging[PlaylistItem]
			q := paging(50, offset)
			q.Set("fields", "next,items(is_local,item(id,uri,name,duration_ms,explicit,track_number,disc_number,artists(id,uri,name),album(id,uri,name,images)),track(id,uri,name,duration_ms,explicit,track_number,disc_number,artists(id,uri,name),album(id,uri,name,images)))")
			if err := c.get(ctx, "v1/playlists/"+id+"/items", q, &p); err != nil {
				return out, err
			}
			for _, it := range p.Items {
				if t := it.Entry(); t != nil && !it.IsLocal && t.URI != "" {
					out = append(out, *t)
				}
			}
			if p.Next == "" || len(p.Items) == 0 || (max > 0 && len(out) >= max) {
				break
			}
		}
		return out, nil
	})
}

// Album fetches album metadata.
func (c *Client) Album(ctx context.Context, id string) (*Album, error) {
	var a Album
	if err := c.get(ctx, "v1/albums/"+id, nil, &a); err != nil {
		return nil, err
	}
	return &a, nil
}

// Track fetches a single track (with artist IDs).
func (c *Client) Track(ctx context.Context, id string) (*Track, error) {
	var t Track
	if err := c.get(ctx, "v1/tracks/"+id, nil, &t); err != nil {
		return nil, err
	}
	return &t, nil
}

// AlbumTracks lists an album's tracks (album field is filled from album).
func (c *Client) AlbumTracks(ctx context.Context, album *Album) ([]Track, error) {
	var out []Track
	for offset := 0; ; offset += 50 {
		var p Paging[Track]
		if err := c.get(ctx, "v1/albums/"+album.ID+"/tracks", paging(50, offset), &p); err != nil {
			return out, err
		}
		for _, t := range p.Items {
			t.Album = *album
			out = append(out, t)
		}
		if p.Next == "" || len(p.Items) == 0 {
			break
		}
	}
	return out, nil
}

// Artist fetches artist metadata.
func (c *Client) Artist(ctx context.Context, id string) (*Artist, error) {
	var a Artist
	if err := c.get(ctx, "v1/artists/"+id, nil, &a); err != nil {
		return nil, err
	}
	return &a, nil
}

// TopTracks pages an artist's popular tracks lazily; see ArtistTopTracks.
type TopTracks struct {
	c      *Client
	artist Artist

	mu     sync.Mutex
	offset int
	seen   map[string]bool
	done   bool
	loaded []Track // everything returned by Next so far
}

// ArtistTopTracks approximates the artist's most popular tracks. The
// top-tracks endpoint is forbidden for development-mode apps and no
// endpoint exposes popularity, so this pages a plain track search for the
// artist name (Spotify ranks it by relevance, which tracks popularity
// closely) and keeps tracks credited to the artist, de-duplicated by title.
//
// The pager is cached per artist for the client's lifetime, so a second call
// returns one that already holds what was fetched before (see Loaded).
func (c *Client) ArtistTopTracks(ar Artist) *TopTracks {
	c.mu.Lock()
	defer c.mu.Unlock()
	if t, ok := c.topTracks[ar.ID]; ok {
		return t
	}
	t := &TopTracks{c: c, artist: ar, seen: map[string]bool{}}
	c.topTracks[ar.ID] = t
	return t
}

// Loaded returns every track Next has returned so far.
func (t *TopTracks) Loaded() []Track {
	t.mu.Lock()
	defer t.mu.Unlock()
	return append([]Track(nil), t.loaded...)
}

// Next returns up to n further tracks, fetching search pages as needed.
func (t *TopTracks) Next(ctx context.Context, n int) ([]Track, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	const pageSize, maxOffset = 10, 200
	var out []Track
	for len(out) < n && !t.done {
		q := url.Values{}
		q.Set("q", t.artist.Name)
		q.Set("type", "track")
		q.Set("limit", strconv.Itoa(pageSize))
		q.Set("offset", strconv.Itoa(t.offset))
		var res SearchResult
		if err := t.c.get(ctx, "v1/search", q, &res); err != nil {
			if len(out) > 0 {
				break
			}
			return nil, err
		}
		t.offset += pageSize
		// Development-mode responses report no "next"; stop on an empty page.
		if len(res.Tracks.Items) == 0 || t.offset >= maxOffset {
			t.done = true
		}
		for _, tr := range res.Tracks.Items {
			byArtist := false
			for _, a := range tr.Artists {
				if a.ID == t.artist.ID {
					byArtist = true
				}
			}
			key := strings.ToLower(tr.Name)
			if !byArtist || t.seen[key] {
				continue
			}
			t.seen[key] = true
			out = append(out, tr)
		}
	}
	t.loaded = append(t.loaded, out...)
	return out, nil
}

// Done reports whether the search results are exhausted.
func (t *TopTracks) Done() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.done
}

// SearchTracks searches tracks only, fetching pages of 10 until want.
func (c *Client) SearchTracks(ctx context.Context, query string, want int) ([]Track, error) {
	const pageSize = 10
	var out []Track
	for offset := 0; offset < want; offset += pageSize {
		q := url.Values{}
		q.Set("q", query)
		q.Set("type", "track")
		q.Set("limit", strconv.Itoa(pageSize))
		q.Set("offset", strconv.Itoa(offset))
		var res SearchResult
		if err := c.get(ctx, "v1/search", q, &res); err != nil {
			if offset > 0 {
				break
			}
			return nil, err
		}
		// Development-mode responses report no "next"; stop on an empty page.
		if len(res.Tracks.Items) == 0 {
			break
		}
		out = append(out, res.Tracks.Items...)
	}
	return out, nil
}

// albumPageSizes are tried in order for the artist albums endpoint. Spotify
// has been lowering its maximum page size (400 "Invalid limit"); the accepted
// size is remembered so later calls don't spend quota on rejected sizes.
var albumPageSizes = []int{50, 20, 10}

// ArtistAlbums lists an artist's albums and singles.
//
// The albums endpoint has a small daily quota in development mode, so results
// are cached for the client's lifetime. When the endpoint fails before
// returning anything (typically 429 QUOTA_EXCEEDED), an album search for the
// artist stands in; the albums are returned together with the endpoint's
// error so callers can log the degradation.
func (c *Client) ArtistAlbums(ctx context.Context, ar Artist) ([]Album, error) {
	c.mu.Lock()
	cached, ok := c.artistAlbums[ar.ID]
	c.mu.Unlock()
	if ok {
		return cached, nil
	}
	out, err := c.artistAlbumsPaged(ctx, ar.ID)
	if err != nil && len(out) == 0 {
		fallback, ferr := c.searchArtistAlbums(ctx, ar)
		if ferr != nil || len(fallback) == 0 {
			return nil, err
		}
		out = fallback
		err = fmt.Errorf("%w; showing album search results instead", err)
	}
	out = dedupeAlbums(out)
	if len(out) > 0 {
		c.mu.Lock()
		c.artistAlbums[ar.ID] = out
		c.mu.Unlock()
	}
	return out, err
}

// dedupeAlbums drops regional editions: Spotify lists the same release under
// several ids (one per territory/label) with identical name, type and track
// count. The first occurrence wins; a single sharing an album's name is a
// different release and is kept.
func dedupeAlbums(albums []Album) []Album {
	seen := make(map[string]bool, len(albums))
	out := albums[:0]
	for _, al := range albums {
		key := strings.ToLower(strings.TrimSpace(al.Name)) + "|" + al.AlbumType + "|" + strconv.Itoa(al.TotalTracks)
		if seen[al.ID] || seen[key] {
			continue
		}
		seen[al.ID], seen[key] = true, true
		out = append(out, al)
	}
	return out
}

func (c *Client) artistAlbumsPaged(ctx context.Context, id string) ([]Album, error) {
	var out []Album
	c.mu.Lock()
	si := c.albumPage
	c.mu.Unlock()
	for offset := 0; ; {
		q := paging(albumPageSizes[si], offset)
		q.Set("include_groups", "album,single")
		var p Paging[Album]
		if err := c.get(ctx, "v1/artists/"+id+"/albums", q, &p); err != nil {
			if strings.Contains(err.Error(), "Invalid limit") && si+1 < len(albumPageSizes) {
				si++
				c.mu.Lock()
				c.albumPage = si
				c.mu.Unlock()
				continue
			}
			return out, err
		}
		out = append(out, p.Items...)
		if p.Next == "" || len(p.Items) == 0 {
			break
		}
		offset += len(p.Items)
	}
	return out, nil
}

// searchArtistAlbums approximates ArtistAlbums with the search endpoint:
// albums and singles credited to the artist, newest first.
func (c *Client) searchArtistAlbums(ctx context.Context, ar Artist) ([]Album, error) {
	const pageSize, maxOffset = 10, 100
	var out []Album
	seen := map[string]bool{}
	for offset := 0; offset < maxOffset; offset += pageSize {
		q := url.Values{}
		q.Set("q", "artist:\""+ar.Name+"\"")
		q.Set("type", "album")
		q.Set("limit", strconv.Itoa(pageSize))
		q.Set("offset", strconv.Itoa(offset))
		var res SearchResult
		if err := c.get(ctx, "v1/search", q, &res); err != nil {
			if len(out) > 0 {
				break
			}
			return nil, err
		}
		// Development-mode responses report no "next"; stop on an empty page.
		if len(res.Albums.Items) == 0 {
			break
		}
		for _, al := range res.Albums.Items {
			if seen[al.ID] || al.AlbumType != "album" && al.AlbumType != "single" {
				continue
			}
			for _, a := range al.Artists {
				if a.ID == ar.ID {
					seen[al.ID] = true
					out = append(out, al)
					break
				}
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].ReleaseDate > out[j].ReleaseDate })
	return out, nil
}

// FollowedArtists lists artists the user follows (cursor paged).
// Cached for the session.
func (c *Client) FollowedArtists(ctx context.Context) ([]Artist, error) {
	return memoList(c, "artists", func() ([]Artist, error) {
		var out []Artist
		after := ""
		for {
			q := url.Values{}
			q.Set("type", "artist")
			q.Set("limit", "50")
			if after != "" {
				q.Set("after", after)
			}
			var res struct {
				Artists struct {
					Items   []Artist `json:"items"`
					Next    string   `json:"next"`
					Cursors struct {
						After string `json:"after"`
					} `json:"cursors"`
				} `json:"artists"`
			}
			if err := c.get(ctx, "v1/me/following", q, &res); err != nil {
				return out, err
			}
			out = append(out, res.Artists.Items...)
			if res.Artists.Next == "" || res.Artists.Cursors.After == "" || len(res.Artists.Items) == 0 {
				break
			}
			after = res.Artists.Cursors.After
		}
		return out, nil
	})
}

// RecentlyPlayed returns the play history (newest first).
func (c *Client) RecentlyPlayed(ctx context.Context, limit int) ([]PlayHistory, error) {
	q := url.Values{}
	q.Set("limit", strconv.Itoa(limit))
	var res struct {
		Items []PlayHistory `json:"items"`
	}
	if err := c.get(ctx, "v1/me/player/recently-played", q, &res); err != nil {
		return nil, err
	}
	return res.Items, nil
}

// Saved checks which of the given URIs (tracks, albums, artists) are in
// the user's library. Flags are cached for the session, so only URIs not
// looked up before are fetched; SetSaved keeps the cache current.
func (c *Client) Saved(ctx context.Context, uris []string) (map[string]bool, error) {
	out := make(map[string]bool, len(uris))
	var missing []string
	c.mu.Lock()
	for _, u := range uris {
		if f, ok := c.saved[u]; ok {
			out[u] = f
		} else if _, queued := out[u]; !queued && u != "" {
			out[u] = false
			missing = append(missing, u)
		}
	}
	c.mu.Unlock()
	for i := 0; i < len(missing); i += 50 {
		end := min(i+50, len(missing))
		chunk := missing[i:end]
		q := url.Values{}
		q.Set("uris", strings.Join(chunk, ","))
		var flags []bool
		if err := c.get(ctx, "v1/me/library/contains", q, &flags); err != nil {
			return out, err
		}
		c.mu.Lock()
		for j, f := range flags {
			if j < len(chunk) {
				out[chunk[j]] = f
				c.saved[chunk[j]] = f
			}
		}
		c.mu.Unlock()
	}
	return out, nil
}

// SavedCached reports whether uri is in the library according to the
// session cache; known is false when it has not been looked up yet.
func (c *Client) SavedCached(uri string) (saved, known bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	saved, known = c.saved[uri]
	return saved, known
}

// SetSaved adds (save=true) or removes a track, album or artist from the
// user's library via the consolidated /me/library endpoint. Artists need the
// user-follow-modify scope.
func (c *Client) SetSaved(ctx context.Context, uri string, save bool) error {
	method := "PUT"
	if !save {
		method = "DELETE"
	}
	q := url.Values{}
	q.Set("uris", uri)
	if _, err := c.d.WebAPI(ctx, method, "v1/me/library", q); err != nil {
		return err
	}
	c.mu.Lock()
	c.saved[uri] = save
	c.mu.Unlock()
	// The library changed: the affected cached list is stale.
	switch {
	case strings.HasPrefix(uri, "spotify:track:"):
		c.forget("liked:")
	case strings.HasPrefix(uri, "spotify:album:"):
		c.forget("albums:")
	case strings.HasPrefix(uri, "spotify:artist:"):
		c.forget("artists")
	}
	return nil
}
