// Package station resolves Spotify player contexts (radio stations, albums,
// playlists) into track lists through the spclient service, the same
// backend the embedded player uses. The public Web API offers no way to
// list a station, and its metadata endpoints are restricted for
// development-mode apps, so this talks to spclient directly with the
// player's own access token.
package station

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	librespot "github.com/devgianlu/go-librespot"
	connectpb "github.com/devgianlu/go-librespot/proto/spotify/connectstate"
	extmetadatapb "github.com/devgianlu/go-librespot/proto/spotify/extendedmetadata"
	metadatapb "github.com/devgianlu/go-librespot/proto/spotify/metadata"
	"google.golang.org/protobuf/proto"

	"github.com/nils/spotify/internal/spotify"
)

// TokenFunc returns the player session's access token.
type TokenFunc func(ctx context.Context) (string, error)

// Client talks to spclient.
type Client struct {
	token TokenFunc
	http  *http.Client
	base  string
}

// New builds a client; token comes from the embedded player.
func New(token TokenFunc) *Client {
	return &Client{
		token: token,
		http:  &http.Client{Timeout: 30 * time.Second},
		base:  "https://spclient.wg.spotify.com",
	}
}

// ArtistRadioURI is the context URI for an artist's radio station.
func ArtistRadioURI(artistID string) string { return "spotify:station:artist:" + artistID }

// Pager walks a context's tracks page by page. Radio stations keep
// producing pages, so a Pager over one is effectively endless.
type Pager struct {
	c        *Client
	uri      string
	pages    []*connectpb.ContextPage
	page     int // index into pages
	idx      int // next track within pages[page]
	resolved bool
	done     bool
}

// Open prepares to read the tracks of contextURI; nothing is fetched until Next.
func (c *Client) Open(contextURI string) *Pager {
	return &Pager{c: c, uri: contextURI}
}

// Done reports whether the context has no further tracks.
func (p *Pager) Done() bool { return p.done }

// Next returns up to n further tracks with full metadata.
func (p *Pager) Next(ctx context.Context, n int) ([]spotify.Track, error) {
	if !p.resolved {
		var spotCtx connectpb.Context
		if err := p.c.getJSON(ctx, "/context-resolve/v1/"+url.PathEscape(p.uri), &spotCtx); err != nil {
			return nil, fmt.Errorf("resolve %s: %w", p.uri, err)
		}
		p.pages = spotCtx.Pages
		p.resolved = true
	}
	var uris []string
	for len(uris) < n && !p.done {
		if p.page >= len(p.pages) {
			// Chain to the next page, if the last one names it.
			if len(p.pages) == 0 || p.pages[len(p.pages)-1].NextPageUrl == "" {
				p.done = true
				break
			}
			next, err := p.c.page(ctx, p.pages[len(p.pages)-1].NextPageUrl)
			if err != nil {
				if len(uris) > 0 {
					break // keep what we have; retry on the next call
				}
				return nil, fmt.Errorf("resolve %s: %w", p.uri, err)
			}
			p.pages = append(p.pages, next)
		}
		page := p.pages[p.page]
		if len(page.Tracks) == 0 && page.PageUrl != "" && p.idx == 0 {
			loaded, err := p.c.page(ctx, page.PageUrl)
			if err != nil {
				return nil, fmt.Errorf("resolve %s: %w", p.uri, err)
			}
			p.pages[p.page] = loaded
			page = loaded
		}
		for p.idx < len(page.Tracks) && len(uris) < n {
			if u := page.Tracks[p.idx].Uri; u != "" {
				uris = append(uris, u)
			}
			p.idx++
		}
		if p.idx >= len(page.Tracks) {
			p.page++
			p.idx = 0
		}
	}
	if len(uris) == 0 {
		return nil, nil
	}
	return p.c.tracksMetadata(ctx, uris)
}

// page fetches a context page from an hm:// URL, which maps onto spclient.
func (c *Client) page(ctx context.Context, hmURL string) (*connectpb.ContextPage, error) {
	if !strings.HasPrefix(hmURL, "hm://") {
		return nil, fmt.Errorf("invalid page url %q", hmURL)
	}
	var page connectpb.ContextPage
	if err := c.getJSON(ctx, "/"+strings.TrimPrefix(hmURL, "hm://"), &page); err != nil {
		return nil, err
	}
	return &page, nil
}

func (c *Client) do(ctx context.Context, method, path string, body []byte) ([]byte, error) {
	tok, err := c.token(ctx)
	if err != nil {
		return nil, fmt.Errorf("access token: %w", err)
	}
	var rdr io.Reader
	if body != nil {
		rdr = bytesReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, rdr)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+tok)
	if body != nil {
		req.Header.Set("Content-Type", "application/x-protobuf")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s %s: %s", method, path, resp.Status)
	}
	return data, nil
}

func (c *Client) getJSON(ctx context.Context, path string, out any) error {
	data, err := c.do(ctx, http.MethodGet, path, nil)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, out)
}

// tracksMetadata fetches TRACK_V4 metadata for the URIs in batches and
// returns tracks in the given order (unknown ones are dropped).
func (c *Client) tracksMetadata(ctx context.Context, uris []string) ([]spotify.Track, error) {
	const batch = 50
	byURI := make(map[string]spotify.Track, len(uris))
	for start := 0; start < len(uris); start += batch {
		end := start + batch
		if end > len(uris) {
			end = len(uris)
		}
		req := &extmetadatapb.BatchedEntityRequest{}
		for _, u := range uris[start:end] {
			req.EntityRequest = append(req.EntityRequest, &extmetadatapb.EntityRequest{
				EntityUri: u,
				Query:     []*extmetadatapb.ExtensionQuery{{ExtensionKind: extmetadatapb.ExtensionKind_TRACK_V4}},
			})
		}
		body, err := proto.Marshal(req)
		if err != nil {
			return nil, err
		}
		data, err := c.do(ctx, http.MethodPost, "/extended-metadata/v0/extended-metadata", body)
		if err != nil {
			return nil, fmt.Errorf("track metadata: %w", err)
		}
		var resp extmetadatapb.BatchedExtensionResponse
		if err := proto.Unmarshal(data, &resp); err != nil {
			return nil, fmt.Errorf("track metadata: %w", err)
		}
		for _, arr := range resp.ExtendedMetadata {
			if arr.ExtensionKind != extmetadatapb.ExtensionKind_TRACK_V4 {
				continue
			}
			for _, ed := range arr.ExtensionData {
				if ed.Header != nil && ed.Header.StatusCode != 200 || ed.ExtensionData == nil {
					continue
				}
				var t metadatapb.Track
				if err := ed.ExtensionData.UnmarshalTo(&t); err != nil {
					continue
				}
				byURI[ed.EntityUri] = convertTrack(&t)
			}
		}
	}
	out := make([]spotify.Track, 0, len(uris))
	for _, u := range uris {
		if t, ok := byURI[u]; ok {
			out = append(out, t)
		}
	}
	return out, nil
}

func convertTrack(t *metadatapb.Track) spotify.Track {
	id := librespot.GidToBase62(t.Gid)
	out := spotify.Track{
		ID:         id,
		URI:        "spotify:track:" + id,
		Name:       t.GetName(),
		DurationMs: int(t.GetDuration()),
		Explicit:   t.GetExplicit(),
		TrackNo:    int(t.GetNumber()),
		DiscNo:     int(t.GetDiscNumber()),
	}
	for _, ar := range t.Artist {
		aid := librespot.GidToBase62(ar.Gid)
		out.Artists = append(out.Artists, spotify.Artist{ID: aid, URI: "spotify:artist:" + aid, Name: ar.GetName()})
	}
	if al := t.Album; al != nil {
		alid := librespot.GidToBase62(al.Gid)
		out.Album = spotify.Album{ID: alid, URI: "spotify:album:" + alid, Name: al.GetName()}
		imgs := al.Cover
		if al.CoverGroup != nil {
			imgs = append(imgs, al.CoverGroup.Image...)
		}
		for _, im := range imgs {
			px := imagePixels(im.GetSize())
			out.Album.Images = append(out.Album.Images, spotify.Image{
				URL:    "https://i.scdn.co/image/" + hex.EncodeToString(im.FileId),
				Width:  px,
				Height: px,
			})
		}
	}
	return out
}

func imagePixels(s metadatapb.Image_Size) int {
	switch s {
	case metadatapb.Image_SMALL:
		return 64
	case metadatapb.Image_LARGE:
		return 640
	case metadatapb.Image_XLARGE:
		return 1000
	}
	return 300
}
