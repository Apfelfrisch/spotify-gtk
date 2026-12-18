package backend

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/devgianlu/go-librespot/daemon"
)

// remoteVolumeMax is the top of the Connect protocol's volume scale.
const remoteVolumeMax = 65535

// Device is a Spotify Connect device of the account.
type Device struct {
	ID          string
	Name        string
	Type        string  // lowercase, e.g. "computer", "smartphone", "speaker"
	Volume      float64 // 0..1
	Self        bool
	Active      bool
	CanTransfer bool
}

// NowPlaying is what the active device reports playing.
type NowPlaying struct {
	URI      string
	Context  string // URI of the album, playlist, ... that plays
	Name     string
	Artist   string
	Playing  bool
	Position int64 // ms
	Duration int64 // ms
}

// Devices is the account's Connect cluster: its online devices and what the
// active one plays.
type Devices struct {
	List       []Device
	NowPlaying *NowPlaying
}

func (d *Devices) Active() *Device {
	if d == nil {
		return nil
	}
	if i := slices.IndexFunc(d.List, func(dev Device) bool { return dev.Active }); i >= 0 {
		return &d.List[i]
	}
	return nil
}

// Remote returns the device playing when it is not this one, or nil.
func (d *Devices) Remote() *Device {
	if act := d.Active(); act != nil && !act.Self {
		return act
	}
	return nil
}

func (np *NowPlaying) Track() *Track {
	t := &Track{URI: np.URI, Name: np.Name, Position: np.Position, Duration: int(np.Duration)}
	if np.Artist != "" {
		t.Artists = []string{np.Artist}
	}
	return t
}

func convertDevices(c *daemon.ApiConnectDevices) *Devices {
	out := &Devices{}
	if c == nil {
		return out
	}
	for _, d := range c.Devices {
		if d.IsOffline {
			continue
		}
		out.List = append(out.List, Device{
			ID:          d.Id,
			Name:        d.Name,
			Type:        d.Type,
			Volume:      float64(d.Volume) / remoteVolumeMax,
			Self:        d.IsSelf,
			Active:      d.IsActive,
			CanTransfer: d.CanTransfer,
		})
	}
	if np := c.ApiConnectNowPlaying; np != nil {
		out.NowPlaying = &NowPlaying{
			URI:      np.TrackUri,
			Context:  np.ContextUri,
			Name:     np.TrackName,
			Artist:   np.ArtistName,
			Playing:  np.Playing,
			Position: np.Position,
			Duration: np.Duration,
		}
	}
	return out
}

// Devices returns the latest Connect cluster; it is empty until Spotify has
// sent one.
func (b *Backend) Devices(ctx context.Context) (*Devices, error) {
	res, err := b.call(ctx, daemon.ApiRequestTypeConnectDevices, nil)
	if errors.Is(err, daemon.ErrNotFound) {
		return &Devices{}, nil
	}
	if err != nil {
		return nil, err
	}
	c, ok := res.(*daemon.ApiConnectDevices)
	if !ok {
		return nil, fmt.Errorf("unexpected devices type %T", res)
	}
	return convertDevices(c), nil
}

// Transfer moves the playback to the device id, this one included.
func (b *Backend) Transfer(ctx context.Context, id string) error {
	_, err := b.call(ctx, daemon.ApiRequestTypeConnectTransfer, daemon.ApiConnectTransfer{DeviceId: id})
	return err
}

// Remote controls another device of the account.
type Remote struct {
	b  *Backend
	id string
}

func (b *Backend) Remote(id string) *Remote { return &Remote{b: b, id: id} }

func (r *Remote) command(ctx context.Context, cmd daemon.ApiConnectCommand) error {
	cmd.DeviceId = r.id
	_, err := r.b.call(ctx, daemon.ApiRequestTypeConnectCommand, cmd)
	return err
}

func (r *Remote) Play(ctx context.Context, uri, skipTo string) error {
	return r.command(ctx, daemon.ApiConnectCommand{Endpoint: daemon.ConnectCommandEndpointPlay, Uri: uri, SkipToUri: skipTo})
}

func (r *Remote) Resume(ctx context.Context) error {
	return r.command(ctx, daemon.ApiConnectCommand{Endpoint: daemon.ConnectCommandEndpointResume})
}

func (r *Remote) Pause(ctx context.Context) error {
	return r.command(ctx, daemon.ApiConnectCommand{Endpoint: daemon.ConnectCommandEndpointPause})
}

func (r *Remote) Next(ctx context.Context) error {
	return r.command(ctx, daemon.ApiConnectCommand{Endpoint: daemon.ConnectCommandEndpointSkipNext})
}

func (r *Remote) Prev(ctx context.Context) error {
	return r.command(ctx, daemon.ApiConnectCommand{Endpoint: daemon.ConnectCommandEndpointSkipPrev})
}

func (r *Remote) Seek(ctx context.Context, ms int64) error {
	return r.command(ctx, daemon.ApiConnectCommand{Endpoint: daemon.ConnectCommandEndpointSeekTo, Position: ms})
}

// SetVolume sets the device's volume, v in 0..1.
func (r *Remote) SetVolume(ctx context.Context, v float64) error {
	v = min(max(v, 0), 1)
	return r.command(ctx, daemon.ApiConnectCommand{Endpoint: daemon.ConnectCommandEndpointSetVolume, Volume: int32(v * remoteVolumeMax)})
}
