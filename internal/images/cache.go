// Package images fetches cover art through a disk cache. Decoded images are
// not kept: the UI keeps the textures it makes from them, and the files
// stay in the system's page cache.
package images

import (
	"bytes"
	"context"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"time"

	"golang.org/x/sync/singleflight"

	"github.com/nils/spotify/internal/diskcache"
)

// Cache resolves image URLs to decoded images.
type Cache struct {
	disk      *diskcache.Store
	client    *http.Client
	downloads singleflight.Group
}

func New(disk *diskcache.Store) *Cache {
	return &Cache{disk: disk, client: &http.Client{Timeout: 20 * time.Second}}
}

// Get returns the decoded image for url, fetching it if needed. Concurrent
// requests for the same url share one download.
func (c *Cache) Get(ctx context.Context, url string) (image.Image, error) {
	if url == "" {
		return nil, fmt.Errorf("empty url")
	}
	data, err := c.bytes(ctx, url)
	if err != nil {
		return nil, err
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("decode %s: %w", url, err)
	}
	return img, nil
}

func (c *Cache) bytes(ctx context.Context, url string) ([]byte, error) {
	if data, err := c.disk.Get(url); err == nil {
		return data, nil
	}
	ch := c.downloads.DoChan(url, func() (any, error) {
		data, err := c.download(ctx, url)
		if err == nil {
			_ = c.disk.Put(url, data)
		}
		return data, err
	})
	select {
	case r := <-ch:
		if r.Err != nil {
			return nil, r.Err
		}
		return r.Val.([]byte), nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (c *Cache) download(ctx context.Context, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("GET %s: %s", url, resp.Status)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 8<<20))
}
