package ui

import (
	"container/list"
	"context"
	"image"
	"time"

	"codeberg.org/puregotk/puregotk/v4/adw"
	"codeberg.org/puregotk/puregotk/v4/gdk"
	"codeberg.org/puregotk/puregotk/v4/glib"
	"codeberg.org/puregotk/puregotk/v4/gtk"
	xdraw "golang.org/x/image/draw"

	"github.com/nils/spotify/internal/images"
	"github.com/nils/spotify/internal/spotify"
)

// textures turns cover URLs into GPU textures scaled for one display size,
// and keeps the most recent, since list rows re-request them on every
// scroll. Requests for a texture that is being made wait for it.
type textures struct {
	imgs    *images.Cache
	max     int
	items   map[texKey]*list.Element
	order   *list.List
	pending map[texKey][]func(*gdk.MemoryTexture)
}

type texKey struct {
	url string
	px  int
}

type texEntry struct {
	key texKey
	tex *gdk.MemoryTexture
}

func newTextures(imgs *images.Cache, max int) *textures {
	return &textures{imgs: imgs, max: max, items: map[texKey]*list.Element{}, order: list.New(), pending: map[texKey][]func(*gdk.MemoryTexture){}}
}

func (t *textures) cached(k texKey) *gdk.MemoryTexture {
	if el, ok := t.items[k]; ok {
		t.order.MoveToFront(el)
		return el.Value.(*texEntry).tex
	}
	return nil
}

func (t *textures) store(k texKey, tex *gdk.MemoryTexture) {
	t.items[k] = t.order.PushFront(&texEntry{key: k, tex: tex})
	for t.order.Len() > t.max {
		el := t.order.Back()
		e := el.Value.(*texEntry)
		t.order.Remove(el)
		delete(t.items, e.key)
		e.tex.Unref()
	}
}

// load calls done on the main thread with the texture for url at px pixels,
// or nil if it cannot be loaded. The texture stays owned by the cache.
func (t *textures) load(url string, px int, done func(*gdk.MemoryTexture)) {
	k := texKey{url, px}
	if tex := t.cached(k); tex != nil {
		done(tex)
		return
	}
	if waiting, ok := t.pending[k]; ok {
		t.pending[k] = append(waiting, done)
		return
	}
	t.pending[k] = []func(*gdk.MemoryTexture){done}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		var rgba *image.RGBA
		if im, err := t.imgs.Get(ctx, url); err == nil {
			rgba = scaled(im, px)
		}
		runOnMain(func() {
			var tex *gdk.MemoryTexture
			if rgba != nil {
				b := rgba.Bounds()
				bytes := glib.NewBytes(rgba.Pix, uint(len(rgba.Pix)))
				tex = gdk.NewMemoryTexture(int32(b.Dx()), int32(b.Dy()), gdk.MemoryR8g8b8a8PremultipliedValue, bytes, uint(rgba.Stride))
				bytes.Unref()
				t.store(k, tex)
			}
			waiting := t.pending[k]
			delete(t.pending, k)
			for _, done := range waiting {
				done(tex)
			}
		})
	}()
}

// scaled fits im into a px square; covers can be 640px, we rarely show more
// than ~300.
func scaled(im image.Image, px int) *image.RGBA {
	b := im.Bounds()
	w, h := b.Dx(), b.Dy()
	if w > px || h > px {
		if w >= h {
			h, w = h*px/w, px
		} else {
			w, h = w*px/h, px
		}
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	xdraw.ApproxBiLinear.Scale(dst, dst.Bounds(), im, b, xdraw.Src, nil)
	return dst
}

// cover is a fixed-size, rounded album/playlist image that loads in the
// background and shows a music note until it has.
type cover struct {
	frame *adw.Bin
	img   *gtk.Image
	tex   *textures
	size  int
	url   string
}

func newCover(tex *textures, size int) *cover {
	c := &cover{img: gtk.NewImage(), tex: tex, size: size}
	c.img.SetSizeRequest(int32(size), int32(size))
	c.placeholder()
	c.frame = coverFrame(&c.img.Widget, size)
	return c
}

// coverFrame holds child in a square of size pixels, clipped to the rounded
// corners covers have. It takes over the caller's reference to child.
func coverFrame(child *gtk.Widget, size int) *adw.Bin {
	frame := adw.NewBin()
	frame.SetChild(child)
	child.Unref()
	frame.SetSizeRequest(int32(size), int32(size))
	frame.SetHalign(gtk.AlignStartValue)
	frame.SetValign(gtk.AlignCenterValue)
	frame.SetOverflow(gtk.OverflowHiddenValue)
	frame.AddCssClass("cover")
	if size < 64 {
		frame.AddCssClass("small")
	}
	return frame
}

func (c *cover) widget() *gtk.Widget { return &c.frame.Widget }

func (c *cover) placeholder() {
	c.img.SetFromIconName("audio-x-generic-symbolic")
	c.img.SetPixelSize(int32(c.size * 3 / 8))
	c.img.AddCssClass("dim-label")
}

func (c *cover) setURL(url string) {
	if url == c.url {
		return
	}
	c.url = url
	c.placeholder()
	if url == "" {
		return
	}
	// The image may be destroyed while loading; hold it until done.
	c.img.Ref()
	c.tex.load(url, c.size*2, func(tex *gdk.MemoryTexture) {
		if tex != nil && c.url == url {
			c.img.RemoveCssClass("dim-label")
			c.img.SetPixelSize(int32(c.size))
			c.img.SetFromPaintable(tex)
		}
		c.img.Unref()
	})
}

// iconTile stands in for a cover where there is no picture, such as Liked
// Songs: a symbolic icon on the accent colour.
func iconTile(icon string, size int) *gtk.Widget {
	img := gtk.NewImageFromIconName(icon)
	img.SetPixelSize(int32(size * 3 / 8))
	frame := coverFrame(&img.Widget, size)
	frame.AddCssClass("icon-tile")
	return &frame.Widget
}

// mosaic shows four covers in a 2×2 square of size pixels with badge, a
// symbolic icon on the accent colour, in its corner.
func mosaic(tex *textures, urls [4]string, size int, badge string) *gtk.Widget {
	grid := gtk.NewGrid()
	for i, url := range urls {
		c := newCover(tex, size/2)
		c.setURL(url)
		grid.Attach(c.widget(), int32(i%2), int32(i/2), 1, 1)
		c.widget().Unref()
	}
	px := max(20, size*9/40)
	icon := gtk.NewImageFromIconName(badge)
	icon.SetPixelSize(int32(px / 2))
	dot := adw.NewBin()
	dot.SetChild(&icon.Widget)
	icon.Unref()
	dot.SetSizeRequest(int32(px), int32(px))
	dot.SetHalign(gtk.AlignEndValue)
	dot.SetValign(gtk.AlignEndValue)
	dot.SetMarginEnd(int32(px / 4))
	dot.SetMarginBottom(int32(px / 4))
	dot.AddCssClass("cover-badge")

	overlay := gtk.NewOverlay()
	overlay.SetChild(&grid.Widget)
	grid.Unref()
	overlay.AddOverlay(&dot.Widget)
	dot.Unref()

	frame := coverFrame(&overlay.Widget, size)
	frame.AddCssClass("mosaic")
	return &frame.Widget
}

// mosaicCovers picks the covers, px pixels or more, of the first four
// albums among tracks; ok is false when there are fewer than four.
func mosaicCovers(tracks []spotify.Track, px int) (urls [4]string, ok bool) {
	n := 0
	seen := map[string]bool{}
	for _, t := range tracks {
		url := spotify.SmallestImage(t.Album.Images, px)
		if url == "" || seen[url] {
			continue
		}
		seen[url] = true
		urls[n] = url
		if n++; n == len(urls) {
			return urls, true
		}
	}
	return urls, false
}

// likedArt is Liked Songs' cover: its latest albums with a heart, or the
// heart alone while there are too few of them.
func (a *App) likedArt(tracks []spotify.Track, size int) *gtk.Widget {
	const heart = "sg-heart-filled-symbolic"
	// Each tile is half the size, drawn at twice the pixels.
	if urls, ok := mosaicCovers(tracks, size); ok {
		return mosaic(a.tex, urls, size, heart)
	}
	return iconTile(heart, size)
}

// avatar is a round artist picture with initials until the image loads.
type avatar struct {
	av   *adw.Avatar
	tex  *textures
	size int
	url  string
}

func newAvatar(tex *textures, size int, name string) *avatar {
	a := &avatar{av: adw.NewAvatar(int32(size), name, true), tex: tex, size: size}
	a.av.SetValign(gtk.AlignCenterValue)
	a.av.SetHalign(gtk.AlignCenterValue)
	return a
}

func (a *avatar) widget() *gtk.Widget { return &a.av.Widget }

func (a *avatar) set(name, url string) {
	a.av.SetText(name)
	if url == a.url {
		return
	}
	a.url = url
	a.av.SetCustomImage((*gdk.PaintableBase)(nil))
	if url == "" {
		return
	}
	a.av.Ref()
	a.tex.load(url, a.size*2, func(tex *gdk.MemoryTexture) {
		if tex != nil && a.url == url {
			a.av.SetCustomImage(tex)
		}
		a.av.Unref()
	})
}
