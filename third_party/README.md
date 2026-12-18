# third_party

## go-librespot

Copy of `github.com/devgianlu/go-librespot` **v0.10.7**, used through a
`replace` directive in `go.mod`. Local changes:

- **Keep playback when Spotify idles the device** (`daemon/player.go`,
  `daemon/controls.go`). Spotify clears the active device after it has been
  paused for ten minutes. Upstream reads that cluster update as a transfer
  away and drops the track, context, queue and position. Here a paused device
  goes dormant instead (`goDormant`) and becomes active again on the next play.
  Every activation by a play goes through `AppPlayer.takeOver`, which also
  emits the `active` event. Tests: `daemon/cluster_test.go`, `idlePlayer` and
  the tests after it.

To update: copy the new release over this directory, re-apply the changes
above, run `go test -tags test_unit ./daemon/` here, and bump the version in
`go.mod`.
