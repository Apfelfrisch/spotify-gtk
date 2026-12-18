package diskcache

import (
	"errors"
	"io/fs"
	"os"
	"testing"
	"time"
)

func TestPutGet(t *testing.T) {
	s := New(t.TempDir(), 1<<20)
	if _, err := s.Get("a"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("expected a miss, got %v", err)
	}
	if err := s.Put("a", []byte("one")); err != nil {
		t.Fatal(err)
	}
	if err := s.Put("a", []byte("two")); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Get("a"); err != nil || string(got) != "two" {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestPruneDropsLeastRecentlyUsed(t *testing.T) {
	s := New(t.TempDir(), 25)
	s.pruning = true // no background prune while filling
	old := time.Now().Add(-time.Hour)
	for i, k := range []string{"a", "b", "c"} {
		if err := s.Put(k, make([]byte, 10)); err != nil {
			t.Fatal(err)
		}
		at := old.Add(time.Duration(i) * time.Minute)
		_ = os.Chtimes(s.path(k), at, at)
	}
	if _, err := s.Get("a"); err != nil {
		t.Fatal(err)
	}
	s.pruning = false
	if err := s.Prune(); err != nil {
		t.Fatal(err)
	}
	for k, want := range map[string]bool{"a": true, "b": false, "c": true} {
		if _, err := s.Get(k); (err == nil) != want {
			t.Errorf("%s kept = %v, want %v", k, err == nil, want)
		}
	}
}

func TestClear(t *testing.T) {
	s := New(t.TempDir(), 1<<20)
	_ = s.Put("a", []byte("x"))
	if err := s.Clear(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get("a"); err == nil {
		t.Fatal("a survived Clear")
	}
}

func TestWithoutDirKeepsNothing(t *testing.T) {
	s := New("", 0)
	if err := s.Put("a", []byte("x")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get("a"); err == nil {
		t.Fatal("expected a miss")
	}
}
