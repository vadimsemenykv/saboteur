package traffic

import (
	"sync"
)

const maxSSEClients = 10

// Broadcaster fans out new log entries to registered SSE subscriber channels.
type Broadcaster struct {
	mu      sync.Mutex
	clients map[chan Entry]struct{}
}

// NewBroadcaster returns a ready Broadcaster.
func NewBroadcaster() *Broadcaster {
	return &Broadcaster{clients: make(map[chan Entry]struct{})}
}

// Subscribe registers a new SSE client channel. Returns the channel and a
// cancel function the caller must invoke when the SSE connection closes.
// Returns nil, nil if the client cap is reached.
func (b *Broadcaster) Subscribe() (chan Entry, func()) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.clients) >= maxSSEClients {
		return nil, nil
	}
	ch := make(chan Entry, 16)
	b.clients[ch] = struct{}{}
	cancel := func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		delete(b.clients, ch)
		close(ch)
	}
	return ch, cancel
}

// Publish sends entry to all registered clients. Slow clients are skipped
// (non-blocking send).
func (b *Broadcaster) Publish(e Entry) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for ch := range b.clients {
		select {
		case ch <- e:
		default:
			// Drop for slow client rather than block.
		}
	}
}

// ClientCount returns the number of active SSE subscribers.
func (b *Broadcaster) ClientCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.clients)
}
