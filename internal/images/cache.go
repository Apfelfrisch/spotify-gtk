// Package images fetches cover art with an in-memory LRU and a disk cache.
package images

import (
	"bytes"
	"container/list"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"
)

type entry struct {
	key string
	img image.Image
}

// Cache resolves image URLs to decoded images.
type Cache struct {
	dir    string
	client *http.Client

	mu       sync.Mutex
	items    map[string]*list.Element
	order    *list.List
	maxItems int

	inflight map[string]*sync.WaitGroup
}

func New(dir string, maxItems int) *Cache {
	if dir != "" {
		_ = os.MkdirAll(dir, 0o755)
	}
	return &Cache{
		dir:      dir,
		client:   &http.Client{Timeout: 20 * time.Second},
		items:    make(map[string]*list.Element),
		order:    list.New(),
		maxItems: maxItems,
		inflight: make(map[string]*sync.WaitGroup),
	}
}

func key(url string) string {
	h := sha1.Sum([]byte(url))
	return hex.EncodeToString(h[:])
}

func (c *Cache) lookup(k string) (image.Image, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.items[k]; ok {
		c.order.MoveToFront(el)
		return el.Value.(*entry).img, true
	}
	return nil, false
}

func (c *Cache) store(k string, img image.Image) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.items[k]; ok {
		el.Value.(*entry).img = img
		c.order.MoveToFront(el)
		return
	}
	el := c.order.PushFront(&entry{key: k, img: img})
	c.items[k] = el
	for c.order.Len() > c.maxItems {
		last := c.order.Back()
		c.order.Remove(last)
		delete(c.items, last.Value.(*entry).key)
	}
}

// Get returns the decoded image for url, fetching it if needed. Concurrent
// requests for the same url share one download.
func (c *Cache) Get(ctx context.Context, url string) (image.Image, error) {
	if url == "" {
		return nil, fmt.Errorf("empty url")
	}
	k := key(url)
	if img, ok := c.lookup(k); ok {
		return img, nil
	}

	c.mu.Lock()
	if wg, ok := c.inflight[k]; ok {
		c.mu.Unlock()
		wg.Wait()
		if img, ok := c.lookup(k); ok {
			return img, nil
		}
		return nil, fmt.Errorf("fetch failed")
	}
	wg := &sync.WaitGroup{}
	wg.Add(1)
	c.inflight[k] = wg
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.inflight, k)
		c.mu.Unlock()
		wg.Done()
	}()

	data, err := c.readDisk(k)
	if err != nil {
		data, err = c.download(ctx, url)
		if err != nil {
			return nil, err
		}
		c.writeDisk(k, data)
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("decode %s: %w", url, err)
	}
	c.store(k, img)
	return img, nil
}

func (c *Cache) diskPath(k string) string {
	return filepath.Join(c.dir, k[:2], k)
}

func (c *Cache) readDisk(k string) ([]byte, error) {
	if c.dir == "" {
		return nil, os.ErrNotExist
	}
	return os.ReadFile(c.diskPath(k))
}

func (c *Cache) writeDisk(k string, data []byte) {
	if c.dir == "" {
		return
	}
	p := c.diskPath(k)
	_ = os.MkdirAll(filepath.Dir(p), 0o755)
	_ = os.WriteFile(p, data, 0o644)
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
