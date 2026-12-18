// Package backend embeds the go-librespot daemon in-process and exposes a
// small typed player API plus an event stream. No HTTP server is started;
// requests and events flow over channels.
package backend

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/devgianlu/go-librespot/daemon"
	"github.com/devgianlu/go-librespot/mpris"
)

// Options configures the embedded player.
type Options struct {
	DeviceName   string
	AudioBackend string // "pulseaudio", "alsa", "pipe"
	AudioDevice  string
	Bitrate      int // 96, 160, 320
	VolumeSteps  uint32
	Zeroconf     bool // advertise as Spotify Connect target on the LAN
	MPRIS        bool
	Normalise    bool

	StatePath string // state.json (device id + credentials)
	CacheDir  string // encrypted audio cache
	CacheSize int64  // bytes, 0 = unbounded

	Logger *slog.Logger

	// OnLoginURL is called once when interactive OAuth login is required.
	OnLoginURL func(url string)
}

// Track is the currently loaded track.
type Track struct {
	URI      string
	Name     string
	Artists  []string
	Album    string
	CoverURL string
	Position int64 // ms
	Duration int   // ms
}

// Status is a snapshot of the player.
type Status struct {
	Username      string
	Paused        bool
	Stopped       bool
	Buffering     bool
	Volume        uint32
	VolumeSteps   uint32
	Shuffle       bool
	RepeatContext bool
	RepeatTrack   bool
	Track         *Track
	Context       string // URI of the album, playlist, ... that plays; "" for none
}

// EventKind identifies a player event.
type EventKind string

const (
	EvReady         EventKind = "ready"
	EvActive        EventKind = "active"
	EvInactive      EventKind = "inactive"
	EvMetadata      EventKind = "metadata"
	EvWillPlay      EventKind = "will_play"
	EvPlaying       EventKind = "playing"
	EvNotPlaying    EventKind = "not_playing"
	EvPaused        EventKind = "paused"
	EvStopped       EventKind = "stopped"
	EvSeek          EventKind = "seek"
	EvVolume        EventKind = "volume"
	EvShuffle       EventKind = "shuffle"
	EvRepeatContext EventKind = "repeat_context"
	EvRepeatTrack   EventKind = "repeat_track"
	EvDevices       EventKind = "devices"
)

// Event is a typed player event.
type Event struct {
	Kind      EventKind
	Track     *Track // metadata
	URI       string // playing/paused/seek/...
	Context   string // playing/paused/will_play/not_playing: the context's URI
	Position  int    // seek
	Duration  int    // seek
	Volume    uint32 // volume
	VolumeMax uint32 // volume
	Flag      bool   // shuffle/repeat
	Devices   *Devices
}

// Backend is the embedded librespot player.
type Backend struct {
	opts   Options
	bridge *bridge
	app    *daemon.App
	log    *slog.Logger

	readyOnce sync.Once
	readyCh   chan struct{}

	runErr   error
	runDone  chan struct{}
	runMu    sync.Mutex
	username string
}

// New builds the embedded daemon. Call Run to start it.
func New(opts Options) (*Backend, error) {
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	if opts.DeviceName == "" {
		opts.DeviceName = "spotify-go"
	}
	if opts.AudioBackend == "" {
		opts.AudioBackend = "pulseaudio"
	}
	if opts.AudioDevice == "" {
		opts.AudioDevice = "default"
	}
	if opts.Bitrate == 0 {
		opts.Bitrate = 160
	}
	if opts.VolumeSteps == 0 {
		opts.VolumeSteps = 100
	}
	if opts.StatePath == "" {
		return nil, errors.New("backend: StatePath is required")
	}
	if err := os.MkdirAll(filepath.Dir(opts.StatePath), 0o700); err != nil {
		return nil, err
	}

	b := &Backend{
		opts:    opts,
		bridge:  newBridge(),
		log:     opts.Logger,
		readyCh: make(chan struct{}),
		runDone: make(chan struct{}),
	}

	logger := newLogger(opts.Logger, opts.OnLoginURL)

	cfg := &daemon.Config{
		DeviceName: opts.DeviceName,
		DeviceType: "computer",

		AudioBackend: opts.AudioBackend,
		AudioDevice:  opts.AudioDevice,

		AudioOutputPipeFormat: "s16le",
		MixerControlName:      "Master",

		Bitrate:               opts.Bitrate,
		VolumeSteps:           opts.VolumeSteps,
		InitialVolume:         opts.VolumeSteps,
		NormalisationDisabled: !opts.Normalise,

		ZeroconfEnabled: opts.Zeroconf,
		ZeroconfBackend: "builtin",

		ImageSize: "default",
	}
	cfg.Credentials.Type = "interactive"
	cfg.Credentials.Interactive.CallbackPort = 0
	cfg.Credentials.Zeroconf.PersistCredentials = true
	if opts.CacheDir != "" {
		cfg.Cache.Enabled = true
		cfg.Cache.Dir = opts.CacheDir
		cfg.Cache.SizeLimit = opts.CacheSize
	}

	var media mpris.Server
	if opts.MPRIS {
		srv, err := mpris.NewServer(logger)
		if err != nil {
			opts.Logger.Warn("mpris unavailable, media keys disabled", "error", err)
		} else {
			media = srv
		}
	}

	app, err := daemon.New(&daemon.Options{
		Logger:      logger,
		Config:      cfg,
		StateStore:  &fileStateStore{path: opts.StatePath},
		APIServer:   b.bridge,
		MediaPlayer: media,
	})
	if err != nil {
		return nil, fmt.Errorf("backend: %w", err)
	}
	b.app = app

	// Watch our own event stream for readiness.
	go b.watchReady()
	return b, nil
}

func (b *Backend) watchReady() {
	ch, cancel := b.bridge.subscribe()
	defer cancel()
	for ev := range ch {
		if ev.Type == daemon.ApiEventTypePlaybackReady {
			b.markReady()
			return
		}
	}
}

func (b *Backend) markReady() {
	b.readyOnce.Do(func() { close(b.readyCh) })
}

// Run starts the daemon and blocks until ctx is cancelled or it fails.
func (b *Backend) Run(ctx context.Context) error {
	err := b.app.Run(ctx)
	b.runMu.Lock()
	b.runErr = err
	b.runMu.Unlock()
	close(b.runDone)
	_ = b.bridge.Close()
	return err
}

// Done is closed when Run has returned. Err reports why.
func (b *Backend) Done() <-chan struct{} { return b.runDone }

func (b *Backend) Err() error {
	b.runMu.Lock()
	defer b.runMu.Unlock()
	return b.runErr
}

// Ready is closed once the session is logged in and playback can start.
func (b *Backend) Ready() <-chan struct{} { return b.readyCh }

// Events subscribes to player events. Call cancel when done.
func (b *Backend) Events() (<-chan Event, func()) {
	raw, cancel := b.bridge.subscribe()
	out := make(chan Event, 64)
	go func() {
		defer close(out)
		for ev := range raw {
			if e, ok := convertEvent(ev); ok {
				out <- e
			}
		}
	}()
	return out, cancel
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func convertTrack(t *daemon.ApiTrack) *Track {
	if t == nil {
		return nil
	}
	tr := &Track{
		URI:      t.Uri,
		Name:     t.Name,
		Artists:  t.ArtistNames,
		Album:    t.AlbumName,
		Position: t.Position,
		Duration: t.Duration,
	}
	if t.AlbumCoverUrl != nil {
		tr.CoverURL = *t.AlbumCoverUrl
	}
	return tr
}

func convertEvent(ev *daemon.ApiEvent) (Event, bool) {
	switch ev.Type {
	case daemon.ApiEventTypePlaybackReady:
		return Event{Kind: EvReady}, true
	case daemon.ApiEventTypeActive:
		return Event{Kind: EvActive}, true
	case daemon.ApiEventTypeInactive:
		return Event{Kind: EvInactive}, true
	case daemon.ApiEventTypeMetadata:
		d, ok := ev.Data.(daemon.ApiEventDataMetadata)
		if !ok {
			return Event{}, false
		}
		t := daemon.ApiTrack(d)
		return Event{Kind: EvMetadata, Track: convertTrack(&t)}, true
	case daemon.ApiEventTypeWillPlay:
		d, _ := ev.Data.(daemon.ApiEventDataWillPlay)
		return Event{Kind: EvWillPlay, URI: d.Uri, Context: d.ContextUri}, true
	case daemon.ApiEventTypePlaying:
		d, _ := ev.Data.(daemon.ApiEventDataPlaying)
		return Event{Kind: EvPlaying, URI: d.Uri, Context: d.ContextUri}, true
	case daemon.ApiEventTypeNotPlaying:
		d, _ := ev.Data.(daemon.ApiEventDataNotPlaying)
		return Event{Kind: EvNotPlaying, URI: d.Uri, Context: d.ContextUri}, true
	case daemon.ApiEventTypePaused:
		d, _ := ev.Data.(daemon.ApiEventDataPaused)
		return Event{Kind: EvPaused, URI: d.Uri, Context: d.ContextUri}, true
	case daemon.ApiEventTypeStopped:
		return Event{Kind: EvStopped}, true
	case daemon.ApiEventTypeSeek:
		d, _ := ev.Data.(daemon.ApiEventDataSeek)
		return Event{Kind: EvSeek, URI: d.Uri, Position: d.Position, Duration: d.Duration}, true
	case daemon.ApiEventTypeVolume:
		d, _ := ev.Data.(daemon.ApiEventDataVolume)
		return Event{Kind: EvVolume, Volume: d.Value, VolumeMax: d.Max}, true
	case daemon.ApiEventTypeShuffleContext:
		d, _ := ev.Data.(daemon.ApiEventDataShuffleContext)
		return Event{Kind: EvShuffle, Flag: d.Value}, true
	case daemon.ApiEventTypeRepeatContext:
		d, _ := ev.Data.(daemon.ApiEventDataRepeatContext)
		return Event{Kind: EvRepeatContext, Flag: d.Value}, true
	case daemon.ApiEventTypeRepeatTrack:
		d, _ := ev.Data.(daemon.ApiEventDataRepeatTrack)
		return Event{Kind: EvRepeatTrack, Flag: d.Value}, true
	case daemon.ApiEventTypeCluster:
		d, ok := ev.Data.(*daemon.ApiConnectDevices)
		if !ok {
			return Event{}, false
		}
		return Event{Kind: EvDevices, Devices: convertDevices(d)}, true
	}
	return Event{}, false
}

const callTimeout = 15 * time.Second

func (b *Backend) call(ctx context.Context, t daemon.ApiRequestType, data any) (any, error) {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	select {
	case <-b.runDone:
		return nil, errors.New("player stopped")
	default:
	}
	return b.bridge.call(ctx, t, data)
}

// Status returns the current player state.
func (b *Backend) Status(ctx context.Context) (*Status, error) {
	res, err := b.call(ctx, daemon.ApiRequestTypeStatus, nil)
	if err != nil {
		return nil, err
	}
	st, ok := res.(*daemon.ApiStatus)
	if !ok {
		return nil, fmt.Errorf("unexpected status type %T", res)
	}
	return &Status{
		Username:      st.Username,
		Paused:        st.Paused,
		Stopped:       st.Stopped,
		Buffering:     st.Buffering,
		Volume:        st.Volume,
		VolumeSteps:   st.VolumeSteps,
		Shuffle:       st.ShuffleContext,
		RepeatContext: st.RepeatContext,
		RepeatTrack:   st.RepeatTrack,
		Track:         convertTrack(st.Track),
		Context:       deref(st.ContextUri),
	}, nil
}

// Play starts a context (track, album, playlist, artist URI); skipTo picks a
// track inside it.
func (b *Backend) Play(ctx context.Context, uri, skipTo string) error {
	_, err := b.call(ctx, daemon.ApiRequestTypePlay, daemon.ApiPlay{Uri: uri, SkipToUri: skipTo})
	return err
}

func (b *Backend) Resume(ctx context.Context) error {
	_, err := b.call(ctx, daemon.ApiRequestTypeResume, nil)
	return err
}

func (b *Backend) Pause(ctx context.Context) error {
	_, err := b.call(ctx, daemon.ApiRequestTypePause, nil)
	return err
}

func (b *Backend) Next(ctx context.Context) error {
	_, err := b.call(ctx, daemon.ApiRequestTypeNext, daemon.ApiNext{})
	return err
}

// SkipTo jumps ahead to uri, a track in the queue or the playing context.
func (b *Backend) SkipTo(ctx context.Context, uri string) error {
	_, err := b.call(ctx, daemon.ApiRequestTypeNext, daemon.ApiNext{Uri: &uri})
	return err
}

func (b *Backend) Prev(ctx context.Context) error {
	_, err := b.call(ctx, daemon.ApiRequestTypePrev, nil)
	return err
}

// Seek to an absolute position in milliseconds.
func (b *Backend) Seek(ctx context.Context, ms int64) error {
	_, err := b.call(ctx, daemon.ApiRequestTypeSeek, daemon.ApiSeek{Position: ms})
	return err
}

// SetVolume sets the volume, v in 0..1.
func (b *Backend) SetVolume(ctx context.Context, v float64) error {
	steps := int32(min(max(v, 0), 1) * float64(b.opts.VolumeSteps))
	_, err := b.call(ctx, daemon.ApiRequestTypeSetVolume, daemon.ApiSetVolume{Volume: steps})
	return err
}

func (b *Backend) SetShuffle(ctx context.Context, on bool) error {
	_, err := b.call(ctx, daemon.ApiRequestTypeSetShufflingContext, on)
	return err
}

func (b *Backend) SetRepeatContext(ctx context.Context, on bool) error {
	_, err := b.call(ctx, daemon.ApiRequestTypeSetRepeatingContext, on)
	return err
}

func (b *Backend) SetRepeatTrack(ctx context.Context, on bool) error {
	_, err := b.call(ctx, daemon.ApiRequestTypeSetRepeatingTrack, on)
	return err
}

func (b *Backend) AddToQueue(ctx context.Context, uri string) error {
	_, err := b.call(ctx, daemon.ApiRequestTypeAddToQueue, uri)
	return err
}

// RemoveFromQueue drops the first upcoming queued entry of uri.
func (b *Backend) RemoveFromQueue(ctx context.Context, uri string) error {
	_, err := b.call(ctx, daemon.ApiRequestTypeRemoveFromQueue, uri)
	return err
}

// Token returns a Web API access token for the logged-in session.
func (b *Backend) Token(ctx context.Context) (string, error) {
	res, err := b.call(ctx, daemon.ApiRequestTypeToken, nil)
	if err != nil {
		return "", err
	}
	t, ok := res.(*daemon.ApiToken)
	if !ok {
		return "", fmt.Errorf("unexpected token type %T", res)
	}
	return t.Token, nil
}
