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
)

// textures turns cover URLs into GPU textures scaled for one display size.
// Decoded images are cached by images.Cache; the textures made from them are
// kept here as well, since list rows re-request them on every scroll.
type textures struct {
	imgs  *images.Cache
	max   int
	items map[texKey]*list.Element
	order *list.List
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
	return &textures{imgs: imgs, max: max, items: map[texKey]*list.Element{}, order: list.New()}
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
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		im, err := t.imgs.Get(ctx, url)
		if err != nil {
			runOnMain(func() { done(nil) })
			return
		}
		rgba := scaled(im, px)
		runOnMain(func() {
			tex := t.cached(k)
			if tex == nil {
				b := rgba.Bounds()
				bytes := glib.NewBytes(rgba.Pix, uint(len(rgba.Pix)))
				tex = gdk.NewMemoryTexture(int32(b.Dx()), int32(b.Dy()), gdk.MemoryR8g8b8a8PremultipliedValue, bytes, uint(rgba.Stride))
				bytes.Unref()
				t.store(k, tex)
			}
			done(tex)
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
	c := &cover{frame: adw.NewBin(), img: gtk.NewImage(), tex: tex, size: size}
	c.img.SetSizeRequest(int32(size), int32(size))
	c.placeholder()
	// The frame clips the image to its rounded corners.
	c.frame.SetChild(&c.img.Widget)
	c.img.Unref()
	c.frame.SetHalign(gtk.AlignStartValue)
	c.frame.SetValign(gtk.AlignCenterValue)
	c.frame.SetOverflow(gtk.OverflowHiddenValue)
	c.frame.AddCssClass("cover")
	if size < 64 {
		c.frame.AddCssClass("small")
	}
	return c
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
