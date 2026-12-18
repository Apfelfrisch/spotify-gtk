// Package diskcache keeps blobs in files named by a hash of their key and
// removes the least recently used ones once the files outgrow a size.
package diskcache

import (
	"crypto/sha1"
	"encoding/hex"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// Store is safe for concurrent use. A Store without a directory keeps
// nothing.
type Store struct {
	dir string
	max int64

	mu      sync.Mutex
	written int64 // bytes put since the last prune
	pruning bool
}

func New(dir string, maxBytes int64) *Store {
	return &Store{dir: dir, max: maxBytes}
}

func (s *Store) path(key string) string {
	h := sha1.Sum([]byte(key))
	name := hex.EncodeToString(h[:])
	return filepath.Join(s.dir, name[:2], name)
}

// Get returns the blob stored under key, or an error satisfying
// errors.Is(err, fs.ErrNotExist).
func (s *Store) Get(key string) ([]byte, error) {
	if s.dir == "" {
		return nil, fs.ErrNotExist
	}
	f, err := os.Open(s.path(key))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	data := make([]byte, info.Size())
	if _, err := io.ReadFull(f, data); err != nil {
		return nil, err
	}
	// The modification time orders blobs for Prune; it need not be exact.
	if now := time.Now(); now.Sub(info.ModTime()) > time.Hour {
		_ = os.Chtimes(f.Name(), now, now)
	}
	return data, nil
}

// Put stores data under key, replacing what was there. Readers never see
// a partly written file.
func (s *Store) Put(key string, data []byte) error {
	if s.dir == "" {
		return nil
	}
	p := s.path(key)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(p), filepath.Base(p)+".*.tmp")
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(f.Name(), p)
	}
	if err != nil {
		_ = os.Remove(f.Name())
		return err
	}
	s.mu.Lock()
	s.written += int64(len(data))
	prune := !s.pruning && s.written > s.max/8
	s.mu.Unlock()
	if prune {
		go s.Prune()
	}
	return nil
}

// Prune removes the least recently used blobs until the store is back under
// nine tenths of its size, and leftovers of interrupted writes.
func (s *Store) Prune() error {
	if s.dir == "" {
		return nil
	}
	s.mu.Lock()
	if s.pruning {
		s.mu.Unlock()
		return nil
	}
	s.pruning = true
	s.written = 0
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.pruning = false
		s.mu.Unlock()
	}()

	type file struct {
		path string
		size int64
		used time.Time
	}
	var files []file
	var total int64
	err := filepath.WalkDir(s.dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		if strings.HasSuffix(p, ".tmp") {
			if time.Since(info.ModTime()) > time.Hour {
				_ = os.Remove(p)
			}
			return nil
		}
		files = append(files, file{p, info.Size(), info.ModTime()})
		total += info.Size()
		return nil
	})
	if err != nil || total <= s.max {
		return err
	}
	slices.SortFunc(files, func(a, b file) int { return a.used.Compare(b.used) })
	for _, f := range files {
		if total <= s.max*9/10 {
			break
		}
		if os.Remove(f.path) == nil {
			total -= f.size
		}
	}
	return nil
}

// Clear removes every blob.
func (s *Store) Clear() error {
	if s.dir == "" {
		return nil
	}
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	for _, e := range entries {
		if err := os.RemoveAll(filepath.Join(s.dir, e.Name())); err != nil {
			return err
		}
	}
	return nil
}
