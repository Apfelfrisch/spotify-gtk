package images

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
)

func pngBytes(t *testing.T) []byte {
	im := image.NewRGBA(image.Rect(0, 0, 4, 4))
	im.Set(1, 1, color.RGBA{R: 255, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, im); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestGetCachesInMemoryAndOnDisk(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		_, _ = w.Write(pngBytes(t))
	}))
	defer srv.Close()

	dir := t.TempDir()
	c := New(dir, 10)
	ctx := context.Background()

	im, err := c.Get(ctx, srv.URL+"/a.png")
	if err != nil {
		t.Fatal(err)
	}
	if im.Bounds().Dx() != 4 {
		t.Fatal("bad decode")
	}
	if _, err := c.Get(ctx, srv.URL+"/a.png"); err != nil {
		t.Fatal(err)
	}
	if hits != 1 {
		t.Fatalf("expected 1 download, got %d", hits)
	}

	// New cache instance with same dir: served from disk, no download.
	c2 := New(dir, 10)
	if _, err := c2.Get(ctx, srv.URL+"/a.png"); err != nil {
		t.Fatal(err)
	}
	if hits != 1 {
		t.Fatalf("expected disk hit, got %d downloads", hits)
	}
}

func TestConcurrentGetSharesDownload(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		_, _ = w.Write(pngBytes(t))
	}))
	defer srv.Close()

	c := New("", 10)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := c.Get(context.Background(), srv.URL+"/x.png"); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if hits != 1 {
		t.Fatalf("expected 1 download, got %d", hits)
	}
}

func TestLRUEviction(t *testing.T) {
	c := New("", 2)
	for _, k := range []string{"a", "b", "c"} {
		c.store(k, image.NewRGBA(image.Rect(0, 0, 1, 1)))
	}
	if _, ok := c.lookup("a"); ok {
		t.Fatal("a should be evicted")
	}
	if _, ok := c.lookup("c"); !ok {
		t.Fatal("c should be present")
	}
}

func TestBadStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(404)
	}))
	defer srv.Close()
	if _, err := New("", 2).Get(context.Background(), srv.URL+"/nope"); err == nil {
		t.Fatal("expected error")
	}
}
