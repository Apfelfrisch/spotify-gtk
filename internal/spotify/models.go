// Package spotify is a minimal typed client for the parts of the Spotify Web
// API this app uses. Requests go through the librespot session, so no
// developer app registration is needed.
package spotify

import "strings"

type Image struct {
	URL    string `json:"url"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
}

type Artist struct {
	ID     string  `json:"id"`
	URI    string  `json:"uri"`
	Name   string  `json:"name"`
	Images []Image `json:"images,omitempty"`
}

type Album struct {
	ID          string   `json:"id"`
	URI         string   `json:"uri"`
	Name        string   `json:"name"`
	AlbumType   string   `json:"album_type"`
	ReleaseDate string   `json:"release_date"`
	TotalTracks int      `json:"total_tracks"`
	Images      []Image  `json:"images"`
	Artists     []Artist `json:"artists"`
}

type Track struct {
	ID         string   `json:"id"`
	URI        string   `json:"uri"`
	Name       string   `json:"name"`
	DurationMs int      `json:"duration_ms"`
	Explicit   bool     `json:"explicit"`
	Popularity int      `json:"popularity"`
	TrackNo    int      `json:"track_number"`
	DiscNo     int      `json:"disc_number"`
	Artists    []Artist `json:"artists"`
	Album      Album    `json:"album"`
}

type Playlist struct {
	ID          string  `json:"id"`
	URI         string  `json:"uri"`
	Name        string  `json:"name"`
	Description string  `json:"description"`
	Images      []Image `json:"images"`
	Owner       struct {
		ID          string `json:"id"`
		DisplayName string `json:"display_name"`
	} `json:"owner"`
	Collaborative bool `json:"collaborative"`
	Tracks        struct {
		Total int `json:"total"`
	} `json:"tracks"` // deprecated name, still sent
	Items struct {
		Total int `json:"total"`
	} `json:"items"`
}

// EditableBy reports whether the user may add and remove the playlist's
// tracks: they own it or it is collaborative.
func (p Playlist) EditableBy(userID string) bool {
	return p.Collaborative || p.OwnedBy(userID)
}

func (p Playlist) OwnedBy(userID string) bool {
	return userID != "" && p.Owner.ID == userID
}

// TrackCount works with both the old and the 2026 field name.
func (p Playlist) TrackCount() int {
	if p.Items.Total > 0 {
		return p.Items.Total
	}
	return p.Tracks.Total
}

type User struct {
	ID          string  `json:"id"`
	URI         string  `json:"uri"`
	DisplayName string  `json:"display_name"`
	Product     string  `json:"product"`
	Country     string  `json:"country"`
	Images      []Image `json:"images"`
}

// Paging is the generic Spotify page envelope.
type Paging[T any] struct {
	Items  []T    `json:"items"`
	Total  int    `json:"total"`
	Limit  int    `json:"limit"`
	Offset int    `json:"offset"`
	Next   string `json:"next"`
}

type SavedTrack struct {
	AddedAt string `json:"added_at"`
	Track   Track  `json:"track"`
}

type SavedAlbum struct {
	AddedAt string `json:"added_at"`
	Album   Album  `json:"album"`
}

type PlaylistItem struct {
	AddedAt string `json:"added_at"`
	IsLocal bool   `json:"is_local"`
	Item    *Track `json:"item"`  // 2026 name
	Track   *Track `json:"track"` // deprecated name
}

// Entry returns the track regardless of which field the API used.
func (p PlaylistItem) Entry() *Track {
	if p.Item != nil {
		return p.Item
	}
	return p.Track
}

type PlayHistory struct {
	PlayedAt string `json:"played_at"`
	Track    Track  `json:"track"`
	Context  *struct {
		URI  string `json:"uri"`
		Type string `json:"type"`
	} `json:"context"`
}

type SearchResult struct {
	Tracks    Paging[Track]    `json:"tracks"`
	Albums    Paging[Album]    `json:"albums"`
	Artists   Paging[Artist]   `json:"artists"`
	Playlists Paging[Playlist] `json:"playlists"`
}

// --- helpers ---

// ArtistNames joins artist names with ", ".
func ArtistNames(as []Artist) string {
	names := make([]string, 0, len(as))
	for _, a := range as {
		names = append(names, a.Name)
	}
	return strings.Join(names, ", ")
}

// SmallestImage picks the image closest to (but not below) the wanted size.
func SmallestImage(imgs []Image, want int) string {
	if len(imgs) == 0 {
		return ""
	}
	best := imgs[0]
	for _, im := range imgs[1:] {
		if im.Width >= want && (best.Width < want || im.Width < best.Width) {
			best = im
		} else if best.Width < want && im.Width > best.Width {
			best = im
		}
	}
	return best.URL
}

// LargestImage returns the biggest image URL.
func LargestImage(imgs []Image) string {
	if len(imgs) == 0 {
		return ""
	}
	best := imgs[0]
	for _, im := range imgs[1:] {
		if im.Width > best.Width {
			best = im
		}
	}
	return best.URL
}
