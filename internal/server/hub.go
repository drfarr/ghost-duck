// Package server is the relay: it pairs anonymous clients and forwards their
// messages. Nothing is stored and message contents are never logged.
package server

import (
	"sync"
	"time"
	"unicode/utf8"

	"github.com/drfarr/ghost-duck/internal/proto"
)

const (
	sendBuffer = 64
	rateBurst  = 8.0 // messages a client may send in a burst
	ratePerSec = 2.0 // sustained messages per second
)

type client struct {
	send    chan proto.Msg
	kill    func() // drops the connection; used when the client can't keep up
	partner *client
	region  string
	queued  bool
	gone    bool

	tokens   float64
	lastSeen time.Time
}

func newClient(kill func()) *client {
	return &client{send: make(chan proto.Msg, sendBuffer), kill: kill, tokens: rateBurst, region: proto.AnyRegion}
}

// Hub holds every connected client, the queue of people waiting for a
// stranger, and the current pairs. All state is guarded by mu.
//
// The queue is a single list in arrival order. A newcomer is paired with the
// longest-waiting person in a compatible region: the same region, or either
// side chose "any".
type Hub struct {
	// Origins are the web pages allowed to connect from a browser, as host
	// patterns like "drfarr.github.io" or "localhost:*". Clients that send no
	// Origin header, like the terminal client, can always connect.
	Origins []string

	mu      sync.Mutex
	clients map[*client]struct{}
	queue   []*client
	now     func() time.Time
}

// DefaultOrigins lets the browser client on the project site, and local
// copies of it, use the relay.
var DefaultOrigins = []string{"drfarr.github.io", "localhost:*", "127.0.0.1:*"}

func NewHub() *Hub {
	return &Hub{Origins: DefaultOrigins, clients: map[*client]struct{}{}, now: time.Now}
}

func (h *Hub) add(c *client) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.clients[c] = struct{}{}
	h.broadcastOnline()
}

func (h *Hub) remove(c *client) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if c.gone {
		return
	}
	h.unpair(c)
	h.dequeue(c)
	delete(h.clients, c)
	c.gone = true
	close(c.send)
	h.broadcastOnline()
}

func (h *Hub) handle(c *client, m proto.Msg) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if c.gone {
		return
	}

	switch m.Type {
	case proto.Find:
		region, ok := proto.NormalizeRegion(m.Region)
		if !ok {
			h.deliver(c, proto.Msg{Type: proto.Error, Text: "Unknown region."})
			return
		}
		h.unpair(c)
		if region != c.region {
			h.dequeue(c)
			c.region = region
			h.broadcastOnline()
		}
		if c.queued {
			return
		}
		for i, other := range h.queue {
			if !compatible(c.region, other.region) {
				continue
			}
			h.queue = append(h.queue[:i], h.queue[i+1:]...)
			other.queued = false
			c.partner, other.partner = other, c
			h.deliver(c, proto.Msg{Type: proto.Matched, Region: other.region})
			h.deliver(other, proto.Msg{Type: proto.Matched, Region: c.region})
			return
		}
		h.queue = append(h.queue, c)
		c.queued = true
		h.deliver(c, proto.Msg{Type: proto.Waiting})

	case proto.Skip:
		h.unpair(c)
		h.dequeue(c)

	case proto.Text:
		if c.partner == nil {
			return
		}
		text := proto.Clean(m.Text)
		if text == "" {
			return
		}
		if utf8.RuneCountInString(text) > proto.MaxTextLen {
			h.deliver(c, proto.Msg{Type: proto.Error, Text: "Message too long."})
			return
		}
		if !h.allow(c) {
			h.deliver(c, proto.Msg{Type: proto.Error, Text: "Slow down a little."})
			return
		}
		h.deliver(c.partner, proto.Msg{Type: proto.Text, Text: text})

	case proto.Typing:
		if c.partner != nil {
			h.deliver(c.partner, proto.Msg{Type: proto.Typing, On: m.On})
		}

	default:
		h.deliver(c, proto.Msg{Type: proto.Error, Text: "Unknown message type."})
	}
}

// unpair ends c's current chat, if any, and tells the partner.
func (h *Hub) unpair(c *client) {
	p := c.partner
	if p == nil {
		return
	}
	c.partner, p.partner = nil, nil
	h.deliver(p, proto.Msg{Type: proto.Left})
}

func (h *Hub) dequeue(c *client) {
	if !c.queued {
		return
	}
	for i, w := range h.queue {
		if w == c {
			h.queue = append(h.queue[:i], h.queue[i+1:]...)
			break
		}
	}
	c.queued = false
}

// deliver queues m for c without blocking. A client whose buffer is full is
// too slow to keep up, so its connection is dropped.
func (h *Hub) deliver(c *client, m proto.Msg) {
	if c.gone {
		return
	}
	select {
	case c.send <- m:
	default:
		c.kill()
	}
}

func compatible(a, b string) bool {
	return a == b || a == proto.AnyRegion || b == proto.AnyRegion
}

// broadcastOnline tells everyone how many people are connected, and how many
// of them they could be matched with.
func (h *Hub) broadcastOnline() {
	total := len(h.clients)
	per := map[string]int{}
	for c := range h.clients {
		per[c.region]++
	}
	for c := range h.clients {
		here := total
		if c.region != proto.AnyRegion {
			here = per[c.region] + per[proto.AnyRegion]
		}
		h.deliver(c, proto.Msg{Type: proto.Online, Count: total, Here: here})
	}
}

// Stats is a snapshot of who is connected, per region. No identities.
type Stats struct {
	Online  int            `json:"online"`
	Regions map[string]int `json:"regions"`
	Waiting map[string]int `json:"waiting"`
}

func (h *Hub) Stats() Stats {
	h.mu.Lock()
	defer h.mu.Unlock()
	s := Stats{Online: len(h.clients), Regions: map[string]int{}, Waiting: map[string]int{}}
	for c := range h.clients {
		s.Regions[c.region]++
	}
	for _, c := range h.queue {
		s.Waiting[c.region]++
	}
	return s
}

// allow is a token bucket: rateBurst messages at once, refilled at ratePerSec.
func (h *Hub) allow(c *client) bool {
	now := h.now()
	if !c.lastSeen.IsZero() {
		c.tokens = min(rateBurst, c.tokens+now.Sub(c.lastSeen).Seconds()*ratePerSec)
	}
	c.lastSeen = now
	if c.tokens < 1 {
		return false
	}
	c.tokens--
	return true
}
