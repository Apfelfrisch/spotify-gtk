package apicache

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"sync"
	"testing"
	"time"

	"github.com/nils/spotify/internal/diskcache"
	"github.com/nils/spotify/internal/webapi"
)

type fakeAPI struct {
	mu    sync.Mutex
	calls []string
	body  string
	err   error
}

func (f *fakeAPI) WebAPI(_ context.Context, method, path string, q url.Values, _ any) (json.RawMessage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, method+" "+path+"?"+q.Encode())
	if f.err != nil {
		return nil, f.err
	}
	return json.RawMessage(f.body), nil
}

func (f *fakeAPI) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func newCache(api *fakeAPI, dir string) (*Cache, *clock) {
	c := New(api, diskcache.New(dir, 1<<20), slog.New(slog.NewTextHandler(io.Discard, nil)))
	clk := &clock{t: time.Unix(1_700_000_000, 0)}
	c.now = clk.now
	return c, clk
}

func get(t *testing.T, ctx context.Context, c *Cache, path string) string {
	t.Helper()
	body, err := c.WebAPI(ctx, "GET", path, url.Values{"limit": {"50"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func TestFreshResponsesComeFromCache(t *testing.T) {
	api := &fakeAPI{body: `"one"`}
	c, clk := newCache(api, t.TempDir())
	ctx := context.Background()
	get(t, ctx, c, "v1/albums/x")
	get(t, ctx, c, "v1/albums/x")
	if api.count() != 1 {
		t.Fatalf("calls %v", api.calls)
	}
	clk.t = clk.t.Add(31 * day)
	api.body = `"two"`
	if got := get(t, ctx, c, "v1/albums/x"); got != `"two"` || api.count() != 2 {
		t.Fatalf("expected a refetch once expired, got %s, calls %v", got, api.calls)
	}
}

func TestUncachedEndpointsPassThrough(t *testing.T) {
	api := &fakeAPI{body: `[true]`}
	c, _ := newCache(api, t.TempDir())
	ctx := context.Background()
	get(t, ctx, c, "v1/me/library/contains")
	get(t, ctx, c, "v1/me/library/contains")
	if api.count() != 2 {
		t.Fatalf("calls %v", api.calls)
	}
}

func TestResponsesSurviveRestart(t *testing.T) {
	dir := t.TempDir()
	api := &fakeAPI{body: `{"id":"x"}`}
	c, _ := newCache(api, dir)
	get(t, context.Background(), c, "v1/albums/x")
	again, _ := newCache(api, dir)
	if got := get(t, context.Background(), again, "v1/albums/x"); got != `{"id":"x"}` || api.count() != 1 {
		t.Fatalf("expected a disk hit, got %s, calls %v", got, api.calls)
	}
}

func TestAllowStaleAndReports(t *testing.T) {
	api := &fakeAPI{body: `"old"`}
	c, clk := newCache(api, t.TempDir())
	get(t, context.Background(), c, "v1/me/tracks")
	clk.t = clk.t.Add(10 * time.Minute)
	api.body = `"new"`

	ctx, cached := Track(AllowStale(context.Background()))
	if got := get(t, ctx, c, "v1/me/tracks"); got != `"old"` || api.count() != 1 {
		t.Fatalf("expected the stale response without a request, got %s", got)
	}
	if !cached.Stale() {
		t.Fatal("report should say stale")
	}

	ctx, fresh := Track(context.Background())
	if got := get(t, ctx, c, "v1/me/tracks"); got != `"new"` {
		t.Fatalf("got %s", got)
	}
	if fresh.Stale() || !fresh.Differs(cached) {
		t.Fatalf("stale=%v differs=%v", fresh.Stale(), fresh.Differs(cached))
	}

	ctx, same := Track(context.Background())
	get(t, ctx, c, "v1/me/tracks")
	if same.Differs(fresh) {
		t.Fatal("same response reported as different")
	}
	if !same.Differs(&Report{bodies: map[string]uint64{}}) {
		t.Fatal("a response the earlier load did not get is a difference")
	}
}

func TestInvalidate(t *testing.T) {
	api := &fakeAPI{body: `"x"`}
	dir := t.TempDir()
	c, clk := newCache(api, dir)
	ctx := context.Background()
	get(t, ctx, c, "v1/me/tracks")
	get(t, ctx, c, "v1/me/albums")
	c.Invalidate("v1/me/tracks")
	clk.t = clk.t.Add(time.Second)
	get(t, ctx, c, "v1/me/tracks")
	get(t, ctx, c, "v1/me/albums")
	if api.count() != 3 {
		t.Fatalf("expected only tracks refetched, calls %v", api.calls)
	}
	get(t, ctx, c, "v1/me/tracks")
	if api.count() != 3 {
		t.Fatalf("the refetched response should be fresh, calls %v", api.calls)
	}

	// Responses read from disk predate any invalidation.
	other, _ := newCache(api, dir)
	other.Invalidate("v1/me/albums")
	get(t, ctx, other, "v1/me/albums")
	if api.count() != 4 {
		t.Fatalf("expected the disk entry to count as invalidated, calls %v", api.calls)
	}
}

func TestWritesInvalidateTheLibrary(t *testing.T) {
	api := &fakeAPI{body: `"x"`}
	c, clk := newCache(api, t.TempDir())
	ctx := context.Background()
	get(t, ctx, c, "v1/me/tracks")
	get(t, ctx, c, "v1/albums/a")
	if _, err := c.WebAPI(ctx, "PUT", "v1/me/library", url.Values{"uris": {"spotify:track:t"}}, nil); err != nil {
		t.Fatal(err)
	}
	clk.t = clk.t.Add(time.Second)
	get(t, ctx, c, "v1/me/tracks")
	get(t, ctx, c, "v1/albums/a")
	if api.count() != 4 {
		t.Fatalf("expected the library list refetched and the album not, calls %v", api.calls)
	}
}

func TestStaleResponseStandsInForFailures(t *testing.T) {
	api := &fakeAPI{body: `"cached"`}
	c, clk := newCache(api, t.TempDir())
	ctx := context.Background()
	get(t, ctx, c, "v1/artists/x/albums")
	clk.t = clk.t.Add(2 * day)

	api.err = fmt.Errorf("%w (retry after 22h)", webapi.ErrTooManyRequests)
	ctx, rep := Track(ctx)
	if got := get(t, ctx, c, "v1/artists/x/albums"); got != `"cached"` || !rep.Stale() {
		t.Fatalf("got %s, stale %v", got, rep.Stale())
	}

	api.err = fmt.Errorf("%w (token rejected)", webapi.ErrNotAuthorized)
	if _, err := c.WebAPI(ctx, "GET", "v1/artists/x/albums", url.Values{"limit": {"50"}}, nil); !errors.Is(err, webapi.ErrNotAuthorized) {
		t.Fatalf("an auth failure must not be hidden, got %v", err)
	}
	if _, err := c.WebAPI(ctx, "GET", "v1/artists/y/albums", nil, nil); err == nil {
		t.Fatal("expected the error when nothing is cached")
	}
}

func TestClear(t *testing.T) {
	api := &fakeAPI{body: `"x"`}
	dir := t.TempDir()
	c, _ := newCache(api, dir)
	get(t, context.Background(), c, "v1/me")
	if err := c.Clear(); err != nil {
		t.Fatal(err)
	}
	get(t, context.Background(), c, "v1/me")
	if api.count() != 2 {
		t.Fatalf("calls %v", api.calls)
	}
}

func TestTTLFor(t *testing.T) {
	for path, want := range map[string]time.Duration{
		"v1/me":                  day,
		"v1/me/tracks":           5 * time.Minute,
		"v1/playlists/p":         5 * time.Minute,
		"v1/playlists/p/items":   5 * time.Minute,
		"v1/artists/a/albums":    day,
		"v1/me/library/contains": 0,
		"v1/me/library":          0,
	} {
		if got := ttlFor(path); got != want {
			t.Errorf("%s: %v, want %v", path, got, want)
		}
	}
}
