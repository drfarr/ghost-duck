package server

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/drfarr/ghost-duck/internal/proto"
)

func testClient(h *Hub) *client {
	c := newClient(func() {})
	h.add(c)
	return c
}

// drain returns every message queued for c, skipping "online" counts.
func drain(c *client) []proto.Msg {
	var out []proto.Msg
	for {
		select {
		case m, ok := <-c.send:
			if !ok {
				return out
			}
			if m.Type != proto.Online {
				out = append(out, m)
			}
		default:
			return out
		}
	}
}

func types(ms []proto.Msg) string {
	var s []string
	for _, m := range ms {
		s = append(s, m.Type)
	}
	return strings.Join(s, ",")
}

func expect(t *testing.T, c *client, want string) []proto.Msg {
	t.Helper()
	got := drain(c)
	if types(got) != want {
		t.Fatalf("got messages [%s], want [%s]", types(got), want)
	}
	return got
}

func pairUp(t *testing.T, h *Hub) (*client, *client) {
	t.Helper()
	a, b := testClient(h), testClient(h)
	h.handle(a, proto.Msg{Type: proto.Find})
	h.handle(b, proto.Msg{Type: proto.Find})
	expect(t, a, "waiting,matched")
	expect(t, b, "matched")
	return a, b
}

func TestFirstFinderWaitsSecondMatches(t *testing.T) {
	pairUp(t, NewHub())
}

func TestFindTwiceDoesNotDoubleQueue(t *testing.T) {
	h := NewHub()
	a := testClient(h)
	h.handle(a, proto.Msg{Type: proto.Find})
	h.handle(a, proto.Msg{Type: proto.Find})
	expect(t, a, "waiting")
	if len(h.queue) != 1 {
		t.Fatalf("queue length = %d, want 1", len(h.queue))
	}
}

func TestMessagesAndTypingAreRelayed(t *testing.T) {
	h := NewHub()
	a, b := pairUp(t, h)

	h.handle(a, proto.Msg{Type: proto.Typing, On: true})
	h.handle(a, proto.Msg{Type: proto.Text, Text: "  hi there\n "})

	got := expect(t, b, "typing,msg")
	if !got[0].On {
		t.Error("typing indicator was not relayed as on")
	}
	if got[1].Text != "hi there" {
		t.Errorf("relayed text = %q, want %q", got[1].Text, "hi there")
	}
	expect(t, a, "") // sender gets nothing back
}

func TestEscapeSequencesAreStripped(t *testing.T) {
	h := NewHub()
	a, b := pairUp(t, h)
	h.handle(a, proto.Msg{Type: proto.Text, Text: "\x1b[2Jboo\x07"})
	got := expect(t, b, "msg")
	if got[0].Text != "[2Jboo" {
		t.Errorf("relayed text = %q, want control characters removed", got[0].Text)
	}
}

func TestBlankAndUnpairedMessagesAreDropped(t *testing.T) {
	h := NewHub()
	a := testClient(h)
	h.handle(a, proto.Msg{Type: proto.Text, Text: "nobody here"})
	expect(t, a, "")

	a, b := pairUp(t, h)
	h.handle(a, proto.Msg{Type: proto.Text, Text: " \n\t "})
	expect(t, b, "")
}

func TestTooLongMessageIsRejected(t *testing.T) {
	h := NewHub()
	a, b := pairUp(t, h)
	h.handle(a, proto.Msg{Type: proto.Text, Text: strings.Repeat("x", proto.MaxTextLen+1)})
	expect(t, a, "error")
	expect(t, b, "")
}

func TestRateLimit(t *testing.T) {
	h := NewHub()
	now := time.Unix(0, 0)
	h.now = func() time.Time { return now }
	a, b := pairUp(t, h)

	for i := 0; i < int(rateBurst)+1; i++ {
		h.handle(a, proto.Msg{Type: proto.Text, Text: "spam"})
	}
	if n := len(drain(b)); n != int(rateBurst) {
		t.Fatalf("partner received %d messages, want burst of %d", n, int(rateBurst))
	}
	expect(t, a, "error")

	now = now.Add(time.Second) // refills ratePerSec tokens
	h.handle(a, proto.Msg{Type: proto.Text, Text: "ok now"})
	expect(t, b, "msg")
}

func TestSkipTellsPartner(t *testing.T) {
	h := NewHub()
	a, b := pairUp(t, h)
	h.handle(a, proto.Msg{Type: proto.Skip})
	expect(t, b, "left")
	expect(t, a, "")
	if a.partner != nil || b.partner != nil {
		t.Fatal("pair not cleared after skip")
	}
}

func TestFindWhileChattingLeavesAndRequeues(t *testing.T) {
	h := NewHub()
	a, b := pairUp(t, h)
	h.handle(a, proto.Msg{Type: proto.Find})
	expect(t, b, "left")
	expect(t, a, "waiting")

	c := testClient(h)
	h.handle(c, proto.Msg{Type: proto.Find})
	expect(t, a, "matched")
	expect(t, c, "matched")
	if a.partner != c {
		t.Fatal("a was not paired with the new client")
	}
}

func TestDisconnectTellsPartnerAndLeavesQueue(t *testing.T) {
	h := NewHub()
	a, b := pairUp(t, h)
	h.remove(a)
	expect(t, b, "left")

	w := testClient(h)
	h.handle(w, proto.Msg{Type: proto.Find})
	h.remove(w)
	if len(h.queue) != 0 {
		t.Fatalf("queue length = %d after disconnect, want 0", len(h.queue))
	}
	h.handle(w, proto.Msg{Type: proto.Find}) // must not panic after removal
}

func TestOnlineCount(t *testing.T) {
	h := NewHub()
	a := testClient(h)
	b := testClient(h)
	last := func(c *client) int {
		n := -1
		for {
			select {
			case m := <-c.send:
				if m.Type == proto.Online {
					n = m.Count
				}
			default:
				return n
			}
		}
	}
	if n := last(a); n != 2 {
		t.Fatalf("a sees %d online, want 2", n)
	}
	h.remove(b)
	if n := last(a); n != 1 {
		t.Fatalf("a sees %d online after b left, want 1", n)
	}
}

// TestOverWebSocket runs two real clients against the HTTP handler.
func TestOverWebSocket(t *testing.T) {
	srv := httptest.NewServer(NewHub())
	defer srv.Close()
	url := "ws" + strings.TrimPrefix(srv.URL, "http")

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	dial := func() *websocket.Conn {
		conn, _, err := websocket.Dial(ctx, url, nil)
		if err != nil {
			t.Fatal(err)
		}
		return conn
	}
	next := func(conn *websocket.Conn, want string) proto.Msg {
		t.Helper()
		for {
			var m proto.Msg
			if err := wsjson.Read(ctx, conn, &m); err != nil {
				t.Fatalf("waiting for %q: %v", want, err)
			}
			if m.Type == proto.Online {
				continue
			}
			if m.Type != want {
				t.Fatalf("got %q, want %q", m.Type, want)
			}
			return m
		}
	}

	a, b := dial(), dial()
	defer a.CloseNow()
	defer b.CloseNow()

	_ = wsjson.Write(ctx, a, proto.Msg{Type: proto.Find})
	next(a, proto.Waiting)
	_ = wsjson.Write(ctx, b, proto.Msg{Type: proto.Find})
	next(a, proto.Matched)
	next(b, proto.Matched)

	_ = wsjson.Write(ctx, b, proto.Msg{Type: proto.Text, Text: "hello stranger"})
	if m := next(a, proto.Text); m.Text != "hello stranger" {
		t.Fatalf("a got %q", m.Text)
	}

	b.Close(websocket.StatusNormalClosure, "")
	next(a, proto.Left)
}
