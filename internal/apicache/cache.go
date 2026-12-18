// Package apicache keeps Spotify Web API responses on disk. How long a
// response counts as fresh depends on its endpoint, see rules.
//
// Callers that can show old data at once and refresh it afterwards load
// with AllowStale, then load again if the Report says anything was stale;
// comparing the two Reports tells whether the data changed.
package apicache

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"hash/fnv"
	"log/slog"
	"net/url"
	"strings"
	"sync"
	"time"

	"golang.org/x/sync/singleflight"

	"github.com/nils/spotify/internal/diskcache"
	"github.com/nils/spotify/internal/webapi"
)

type Doer interface {
	WebAPI(ctx context.Context, method, path string, query url.Values, body any) (json.RawMessage, error)
}

// Cache is a Doer that answers GET requests for cacheable endpoints from
// its store while they are fresh, and with whatever it has when Spotify
// cannot be reached or refuses for rate limits. Successful writes mark
// what they may have changed as out of date.
type Cache struct {
	next    Doer
	disk    *diskcache.Store
	log     *slog.Logger
	now     func() time.Time
	fetches singleflight.Group

	mu sync.Mutex
	// invalid holds, by path prefix, when responses under it went out of
	// date.
	invalid map[string]time.Time
}

// header is the first line of a stored response; the body follows as is.
type header struct {
	Key     string    `json:"key"`
	Fetched time.Time `json:"fetched"`
}

type entry struct {
	header
	body json.RawMessage
}

func New(next Doer, disk *diskcache.Store, log *slog.Logger) *Cache {
	return &Cache{next: next, disk: disk, log: log, now: time.Now, invalid: map[string]time.Time{}}
}

func (c *Cache) WebAPI(ctx context.Context, method, path string, query url.Values, payload any) (json.RawMessage, error) {
	if method != "GET" {
		body, err := c.next.WebAPI(ctx, method, path, query, payload)
		if err == nil {
			for _, prefix := range invalidatedBy(path) {
				c.Invalidate(prefix)
			}
		}
		return body, err
	}
	ttl := ttlFor(path)
	if ttl == 0 {
		return c.next.WebAPI(ctx, method, path, query, payload)
	}
	key := path
	if len(query) > 0 {
		key += "?" + query.Encode()
	}
	rep := reportFrom(ctx)

	cached := c.load(key)
	if cached != nil {
		fresh := c.fresh(cached, ttl)
		if fresh || allowsStale(ctx) {
			rep.served(key, cached.body, !fresh)
			return cached.body, nil
		}
	}
	body, err := c.fetch(ctx, key, path, query)
	if err != nil {
		if cached == nil || !servableInstead(ctx, err) {
			return nil, err
		}
		c.log.Warn("web api unavailable, using cached response", "path", path, "age", c.now().Sub(cached.Fetched).Round(time.Second), "error", err)
		rep.served(key, cached.body, true)
		return cached.body, nil
	}
	rep.served(key, body, false)
	return body, nil
}

// servableInstead reports whether a cached response may stand in after err:
// not when the request was cancelled, nor when Spotify answered that the
// login or the item is no longer valid.
func servableInstead(ctx context.Context, err error) bool {
	return ctx.Err() == nil &&
		!errors.Is(err, webapi.ErrNotAuthorized) &&
		!errors.Is(err, webapi.ErrForbidden) &&
		!errors.Is(err, webapi.ErrNotFound)
}

func (c *Cache) fresh(e *entry, ttl time.Duration) bool {
	if c.now().Sub(e.Fetched) >= ttl {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for prefix, at := range c.invalid {
		if !e.Fetched.After(at) && strings.HasPrefix(e.Key, prefix) {
			return false
		}
	}
	return true
}

// fetch asks Spotify; concurrent requests for one key share the answer.
func (c *Cache) fetch(ctx context.Context, key, path string, query url.Values) (json.RawMessage, error) {
	ch := c.fetches.DoChan(key, func() (any, error) {
		body, err := c.next.WebAPI(ctx, "GET", path, query, nil)
		if err == nil {
			c.save(entry{header{key, c.now()}, body})
		}
		return body, err
	})
	select {
	case r := <-ch:
		if r.Err != nil {
			return nil, r.Err
		}
		return r.Val.(json.RawMessage), nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (c *Cache) load(key string) *entry {
	data, err := c.disk.Get(key)
	if err != nil {
		return nil
	}
	line, body, ok := bytes.Cut(data, []byte("\n"))
	var e entry
	if !ok || json.Unmarshal(line, &e.header) != nil || e.Key != key {
		return nil
	}
	e.body = body
	return &e
}

func (c *Cache) save(e entry) {
	line, err := json.Marshal(e.header)
	if err == nil {
		err = c.disk.Put(e.Key, append(append(line, '\n'), e.body...))
	}
	if err != nil {
		c.log.Warn("api cache", "error", err)
	}
}

// Invalidate marks every response for a path under prefix as out of date.
// Callers allowing stale data still get them until they are fetched again.
func (c *Cache) Invalidate(prefix string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.invalid[prefix] = c.now()
}

// Clear forgets every response, e.g. when another account logs in.
func (c *Cache) Clear() error {
	c.mu.Lock()
	c.invalid = map[string]time.Time{}
	c.mu.Unlock()
	return c.disk.Clear()
}

type ctxKey int

const (
	staleKey ctxKey = iota
	reportKey
)

// AllowStale lets requests made with ctx be answered from the cache however
// old the response is; only what was never fetched is asked for.
func AllowStale(ctx context.Context) context.Context {
	return context.WithValue(ctx, staleKey, true)
}

func allowsStale(ctx context.Context) bool {
	v, _ := ctx.Value(staleKey).(bool)
	return v
}

// Track returns a context whose cacheable requests are noted in the Report.
func Track(ctx context.Context) (context.Context, *Report) {
	r := &Report{bodies: map[string]uint64{}}
	return context.WithValue(ctx, reportKey, r), r
}

func reportFrom(ctx context.Context) *Report {
	r, _ := ctx.Value(reportKey).(*Report)
	return r
}

// Report is what a tracked load was answered with.
type Report struct {
	mu     sync.Mutex
	stale  bool
	bodies map[string]uint64 // hash of the response by request
}

func (r *Report) served(key string, body []byte, stale bool) {
	if r == nil {
		return
	}
	h := fnv.New64a()
	h.Write(body)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.bodies[key] = h.Sum64()
	r.stale = r.stale || stale
}

// Stale reports whether any response was out of date.
func (r *Report) Stale() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.stale
}

// Differs reports whether r got a response that before did not: a
// different one for the same request, or one for a request before did not
// make. Requests only before made are ignored, as a load that finds its
// data in memory need not repeat them.
func (r *Report) Differs(before *Report) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	before.mu.Lock()
	defer before.mu.Unlock()
	for key, h := range r.bodies {
		if old, ok := before.bodies[key]; !ok || old != h {
			return true
		}
	}
	return false
}
