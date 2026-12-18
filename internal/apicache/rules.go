package apicache

import (
	"strings"
	"time"
)

const day = 24 * time.Hour

// rules says how long a response stays fresh, by path; "*" stands for one
// segment. Paths without a rule are not cached. Library state is kept
// briefly, as other devices change it; catalogue data hardly changes.
// Library membership flags are kept by spotify.Client instead.
var rules = []struct {
	pattern string
	ttl     time.Duration
}{
	{"v1/me", day},
	{"v1/me/tracks", 5 * time.Minute},
	{"v1/me/albums", 5 * time.Minute},
	{"v1/me/playlists", 5 * time.Minute},
	{"v1/me/following", 5 * time.Minute},
	{"v1/me/player/recently-played", time.Minute},
	{"v1/playlists/*", 5 * time.Minute},
	{"v1/playlists/*/items", 5 * time.Minute},
	{"v1/albums/*", 30 * day},
	{"v1/albums/*/tracks", 30 * day},
	{"v1/tracks/*", 30 * day},
	{"v1/artists/*", 7 * day},
	// The endpoint has a small daily quota in development mode.
	{"v1/artists/*/albums", day},
	{"v1/search", time.Hour},
}

func ttlFor(path string) time.Duration {
	segs := strings.Split(path, "/")
	for _, r := range rules {
		if matches(strings.Split(r.pattern, "/"), segs) {
			return r.ttl
		}
	}
	return 0
}

func matches(pattern, segs []string) bool {
	if len(pattern) != len(segs) {
		return false
	}
	for i, p := range pattern {
		if p != "*" && p != segs[i] {
			return false
		}
	}
	return true
}

// invalidatedBy names the path prefixes whose responses a successful write
// to path may have changed: its own, and the user's library, as library
// writes go to endpoints of their own (v1/me/library).
func invalidatedBy(path string) []string {
	return []string{path, "v1/me/"}
}
