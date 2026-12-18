package backend

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/devgianlu/go-librespot/daemon"
)

func TestBridgeCallRoundTrip(t *testing.T) {
	b := newBridge()

	// Fake daemon: answer one request.
	go func() {
		req := <-b.Receive()
		if req.Type != daemon.ApiRequestTypeStatus {
			req.Reply(nil, errors.New("wrong type"))
			return
		}
		req.Reply(&daemon.ApiStatus{Username: "nils"}, nil)
	}()

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	res, err := b.call(ctx, daemon.ApiRequestTypeStatus, nil)
	if err != nil {
		t.Fatal(err)
	}
	st, ok := res.(*daemon.ApiStatus)
	if !ok || st.Username != "nils" {
		t.Fatalf("unexpected result %#v", res)
	}
}

func TestBridgeCallTimesOutWithoutDaemon(t *testing.T) {
	b := newBridge()
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := b.call(ctx, daemon.ApiRequestTypeStatus, nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected deadline error, got %v", err)
	}
}

func TestBridgeFanoutAndUnsubscribe(t *testing.T) {
	b := newBridge()
	ch1, cancel1 := b.subscribe()
	ch2, cancel2 := b.subscribe()
	defer cancel2()

	b.Emit(&daemon.ApiEvent{Type: daemon.ApiEventTypeActive})
	for i, ch := range []<-chan *daemon.ApiEvent{ch1, ch2} {
		select {
		case ev := <-ch:
			if ev.Type != daemon.ApiEventTypeActive {
				t.Fatalf("sub %d: wrong event %s", i, ev.Type)
			}
		case <-time.After(time.Second):
			t.Fatalf("sub %d: no event", i)
		}
	}

	cancel1()
	if _, open := <-ch1; open {
		t.Fatal("expected ch1 closed after cancel")
	}
	b.Emit(&daemon.ApiEvent{Type: daemon.ApiEventTypeInactive})
	select {
	case ev := <-ch2:
		if ev.Type != daemon.ApiEventTypeInactive {
			t.Fatalf("wrong event %s", ev.Type)
		}
	case <-time.After(time.Second):
		t.Fatal("ch2 got nothing")
	}

	_ = b.Close()
	if _, open := <-ch2; open {
		t.Fatal("expected ch2 closed after Close")
	}
}

func TestBridgeDropsWhenSubscriberFull(t *testing.T) {
	b := newBridge()
	ch, cancel := b.subscribe()
	defer cancel()
	for i := 0; i < 200; i++ { // buffer is 64; must not block
		b.Emit(&daemon.ApiEvent{Type: daemon.ApiEventTypeSeek})
	}
	if n := len(ch); n != 64 {
		t.Fatalf("expected 64 buffered, got %d", n)
	}
}

func TestConvertEvent(t *testing.T) {
	url := "https://i.scdn.co/image/x"
	ev := &daemon.ApiEvent{
		Type: daemon.ApiEventTypeMetadata,
		Data: daemon.ApiEventDataMetadata(daemon.ApiTrack{
			Uri: "spotify:track:1", Name: "Song", ArtistNames: []string{"A", "B"},
			AlbumName: "Album", AlbumCoverUrl: &url, Position: 1234, Duration: 200000,
		}),
	}
	e, ok := convertEvent(ev)
	if !ok || e.Kind != EvMetadata || e.Track == nil {
		t.Fatalf("bad conversion %#v", e)
	}
	if e.Track.CoverURL != url || e.Track.Duration != 200000 || len(e.Track.Artists) != 2 {
		t.Fatalf("bad track %#v", e.Track)
	}

	vol, ok := convertEvent(&daemon.ApiEvent{Type: daemon.ApiEventTypeVolume, Data: daemon.ApiEventDataVolume{Value: 30, Max: 100}})
	if !ok || vol.Kind != EvVolume || vol.Volume != 30 || vol.VolumeMax != 100 {
		t.Fatalf("bad volume %#v", vol)
	}

	cluster, ok := convertEvent(&daemon.ApiEvent{Type: daemon.ApiEventTypeCluster, Data: &daemon.ApiConnectDevices{
		ActiveDeviceId: "b",
		Devices: []daemon.ApiConnectDevice{
			{Id: "a", Name: "Laptop", IsSelf: true, CanTransfer: true},
			{Id: "b", Name: "Phone", IsActive: true, Volume: 65535, CanTransfer: true},
			{Id: "c", Name: "Old", IsOffline: true},
		},
		ApiConnectNowPlaying: &daemon.ApiConnectNowPlaying{TrackUri: "spotify:track:1", TrackName: "Song", Playing: true},
	}})
	if !ok || cluster.Kind != EvDevices || len(cluster.Devices.List) != 2 {
		t.Fatalf("bad cluster %#v", cluster)
	}
	if act := cluster.Devices.Active(); act == nil || act.Name != "Phone" || act.Volume != 1 {
		t.Fatalf("bad active device %#v", act)
	}
	if np := cluster.Devices.NowPlaying; np == nil || np.Name != "Song" || !np.Playing {
		t.Fatalf("bad now playing %#v", np)
	}

	if _, ok := convertEvent(&daemon.ApiEvent{Type: "bogus"}); ok {
		t.Fatal("unknown event should be dropped")
	}
}

func TestFileStateStoreRoundTrip(t *testing.T) {
	dir := t.TempDir()
	s := &fileStateStore{path: dir + "/sub/state.json"}

	st, err := s.Load()
	if err != nil || st == nil {
		t.Fatalf("load empty: %v %v", st, err)
	}
	st.DeviceId = "abc"
	st.Credentials.Username = "u"
	st.Credentials.Data = []byte{1, 2, 3}
	if err := s.Save(st); err != nil {
		t.Fatal(err)
	}
	st2, err := s.Load()
	if err != nil {
		t.Fatal(err)
	}
	if st2.DeviceId != "abc" || st2.Credentials.Username != "u" || len(st2.Credentials.Data) != 3 {
		t.Fatalf("round trip mismatch %#v", st2)
	}

	if err := ClearCredentials(s.path); err != nil {
		t.Fatal(err)
	}
	st3, _ := s.Load()
	if st3.Credentials.Username != "" || st3.Credentials.Data != nil || st3.DeviceId != "abc" {
		t.Fatalf("clear should keep device id, drop creds: %#v", st3)
	}
}
