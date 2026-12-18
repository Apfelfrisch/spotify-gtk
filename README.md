# spotify-go

A lightweight native Spotify client for Linux. No Electron, no browser engine:
[go-librespot](https://github.com/devgianlu/go-librespot) does playback,
GTK 4 and libadwaita draw the UI, so it looks and behaves like the rest of a
GNOME desktop (light/dark style, accent colour, fonts, icons). Everything is
one Go binary.

Requires a **Spotify Premium** account. Note that librespot-style clients are
not officially supported by Spotify.

## Build

```sh
make deps      # Debian/Ubuntu: installs the libraries below
make build     # -> bin/spotify
```

Native dependencies: `libogg`, `libvorbis`, `flac`, `mpg123`, `alsa` headers for
audio decoding. GTK 4 (4.14+) and libadwaita (1.5+) are only needed at runtime:
the bindings ([puregotk](https://codeberg.org/puregotk/puregotk)) load them
with dlopen, so no GTK headers or cgo bindings are compiled.

## Install (app menu)

```sh
make install     # copies binary, icon and .desktop into ~/.local
```

This puts **spotify-go** in the GNOME/Ubuntu application menu with its icon and
installs the launcher to `~/.local/bin/spotify-go` (ensure that is on your
PATH). `make uninstall` removes them.

## Run

```sh
./bin/spotify
```

On first start a browser tab opens with Spotify's login page. After you log
in, credentials are stored in `~/.config/spotify-go/state.json` and reused.
`./bin/spotify -reset-login` forgets them.

`./bin/spotify spotify:track:...` starts playing a URI right away.

### Web API (search and library)

Spotify blocks `api.spotify.com` for tokens obtained the librespot way, so
search, liked songs, albums, artists and playlists go through a Spotify
developer app in development mode. The app shows a setup screen on first run:

1. Open <https://developer.spotify.com/dashboard> and create an app.
2. Redirect URI: `http://127.0.0.1:8898/callback`, tick **Web API**.
3. Paste the app's Client ID into the setup screen and approve access.

The refresh token is stored in `~/.config/spotify-go/webapi-token.json`.
Development mode apps need the owner to have Premium and allow up to 5 users.
Spotify-owned editorial playlists are not readable by such apps.

## Configuration

`~/.config/spotify-go/config.json` is created on first run:

| key             | default      | notes                                              |
|-----------------|--------------|----------------------------------------------------|
| `device_name`   | `spotify-go` | name shown in Spotify Connect                      |
| `audio_backend` | `pulseaudio` | `pulseaudio` (works with PipeWire), `alsa`, `pipe` |
| `audio_device`  | `default`    | ALSA device when using the alsa backend            |
| `bitrate`       | `320`        | 96, 160 or 320 kbps                                |
| `normalise`     | `true`       | volume normalisation                               |
| `zeroconf`      | `false`      | advertise as a Connect target on the LAN           |
| `mpris`         | `true`       | media keys / desktop integration via D-Bus         |
| `cache_size_mb` | `1024`       | on-disk audio cache limit                          |
| `log_level`     | `info`       | debug, info, warn, error                           |
| `web_api_client_id` | *(empty)* | Client ID of your Spotify developer app            |
| `web_api_port`  | `8898`       | port of the OAuth redirect URI                     |

Caches live in `~/.cache/spotify-go/`.

## Keys

- `Space` play/pause
- `Ctrl+F` search

## Layout

```
cmd/spotify        entrypoint
internal/backend   embeds the go-librespot daemon in-process (no HTTP), typed player API + events
internal/spotify   minimal typed Web API client (search, library, playlists)
internal/webapi    OAuth PKCE login for a developer app + HTTP transport to api.spotify.com
internal/images    cover art cache (memory + disk)
internal/config    config file
internal/ui        GTK 4 / libadwaita UI: sidebar, player bar, views, stylesheet, icons
assets/            application icon (spotify-go.png)
packaging/         .desktop entry for the app menu
```

