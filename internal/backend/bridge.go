package backend

import (
	"context"
	"sync"

	"github.com/devgianlu/go-librespot/daemon"
)

// bridge implements daemon.ApiServer without any HTTP: the daemon pushes
// events into it and pulls requests out of it over plain channels.
type bridge struct {
	requests chan daemon.ApiRequest

	mu     sync.RWMutex
	subs   map[int]chan *daemon.ApiEvent
	nextID int
	closed bool
}

func newBridge() *bridge {
	return &bridge{
		requests: make(chan daemon.ApiRequest),
		subs:     make(map[int]chan *daemon.ApiEvent),
	}
}

// Emit is called by the daemon goroutine for every player event.
func (b *bridge) Emit(ev *daemon.ApiEvent) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	for _, ch := range b.subs {
		select {
		case ch <- ev:
		default:
			// Slow subscriber: drop rather than stall the player.
		}
	}
}

// Receive is consumed by the daemon goroutine.
func (b *bridge) Receive() <-chan daemon.ApiRequest {
	return b.requests
}

// SetAuthCode is for device-code login, which is unused.
func (b *bridge) SetAuthCode(*daemon.ApiDeviceAuth) {}

func (b *bridge) Close() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return nil
	}
	b.closed = true
	for id, ch := range b.subs {
		close(ch)
		delete(b.subs, id)
	}
	return nil
}

// subscribe returns a buffered event channel and a cancel func.
func (b *bridge) subscribe() (<-chan *daemon.ApiEvent, func()) {
	b.mu.Lock()
	defer b.mu.Unlock()
	ch := make(chan *daemon.ApiEvent, 64)
	if b.closed {
		close(ch)
		return ch, func() {}
	}
	id := b.nextID
	b.nextID++
	b.subs[id] = ch
	return ch, func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		if c, ok := b.subs[id]; ok {
			delete(b.subs, id)
			close(c)
		}
	}
}

// call sends a request to the daemon and waits for the reply.
func (b *bridge) call(ctx context.Context, t daemon.ApiRequestType, data any) (any, error) {
	req, wait := daemon.NewApiRequest(t, data)
	select {
	case b.requests <- req:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return wait(ctx)
}
