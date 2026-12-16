package server

import (
	"context"
	"encoding/json"
	"net/http"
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

func TestBrowserOrigins(t *testing.T) {
	h := NewHub()
	h.Origins = []string{"drfarr.github.io", "localhost:*"}
	srv := httptest.NewServer(h)
	defer srv.Close()
	url := "ws" + strings.TrimPrefix(srv.URL, "http")

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	for origin, ok := range map[string]bool{
		"":                         true, // the terminal client sends no Origin
		"https://drfarr.github.io": true,
		"http://localhost:8000":    true,
		"https://evil.example":     false,
	} {
		opts := &websocket.DialOptions{HTTPHeader: http.Header{}}
		if origin != "" {
			opts.HTTPHeader.Set("Origin", origin)
		}
		conn, _, err := websocket.Dial(ctx, url, opts)
		if conn != nil {
			conn.CloseNow()
		}
		if got := err == nil; got != ok {
			t.Errorf("origin %q: connected=%v, want %v (err %v)", origin, got, ok, err)
		}
	}
}

func find(h *Hub, c *client, region string) {
	h.handle(c, proto.Msg{Type: proto.Find, Region: region})
}

func TestRegionsOnlyMatchTheirOwnPool(t *testing.T) {
	h := NewHub()
	eu, na := testClient(h), testClient(h)
	find(h, eu, "eu")
	find(h, na, "na")
	expect(t, eu, "waiting")
	expect(t, na, "waiting")

	eu2 := testClient(h)
	find(h, eu2, "europe") // alias
	expect(t, eu, "matched")
	expect(t, eu2, "matched")
	if eu.partner != eu2 {
		t.Fatal("eu was not paired with the other eu client")
	}
	expect(t, na, "")
}

func TestAnyMatchesEveryRegion(t *testing.T) {
	h := NewHub()
	na := testClient(h)
	find(h, na, "us")
	expect(t, na, "waiting")

	anyone := testClient(h)
	find(h, anyone, "")
	got := expect(t, anyone, "matched")
	if got[0].Region != "na" {
		t.Errorf("matched region = %q, want the partner's region na", got[0].Region)
	}
	expect(t, na, "matched")

	// and a regional newcomer pairs with someone waiting on "any"
	a2, asia := testClient(h), testClient(h)
	find(h, a2, "any")
	find(h, asia, "asia")
	expect(t, a2, "waiting,matched")
	expect(t, asia, "matched")
}

func TestQueueSkipsIncompatibleRegions(t *testing.T) {
	h := NewHub()
	na, eu1, eu2 := testClient(h), testClient(h), testClient(h)
	find(h, na, "na")
	find(h, eu1, "eu")
	find(h, eu2, "oceania")

	c := testClient(h)
	find(h, c, "eu")
	if c.partner != eu1 {
		t.Fatal("eu newcomer should skip the waiting na client and pair with eu")
	}
	anyone := testClient(h)
	find(h, anyone, "any")
	if anyone.partner != na {
		t.Fatal("any newcomer should pair with the longest-waiting client (na)")
	}
}

func TestUnknownRegionIsRejected(t *testing.T) {
	h := NewHub()
	c := testClient(h)
	find(h, c, "atlantis")
	expect(t, c, "error")
	if c.queued {
		t.Fatal("client queued with an unknown region")
	}
}

func TestOnlineHereCountsYourPool(t *testing.T) {
	h := NewHub()
	eu, na, anyone := testClient(h), testClient(h), testClient(h)
	find(h, eu, "eu")
	find(h, na, "na")
	_ = anyone
	lastOnline := func(c *client) proto.Msg {
		var m proto.Msg
		for {
			select {
			case x := <-c.send:
				if x.Type == proto.Online {
					m = x
				}
			default:
				return m
			}
		}
	}
	if m := lastOnline(eu); m.Count != 3 || m.Here != 2 {
		t.Errorf("eu sees %d online, %d here; want 3 and 2 (eu + any)", m.Count, m.Here)
	}
	if m := lastOnline(anyone); m.Here != 3 {
		t.Errorf("any sees %d here, want everyone (3)", m.Here)
	}
}

func TestStatsEndpoint(t *testing.T) {
	h := NewHub()
	a, b := testClient(h), testClient(h)
	find(h, a, "eu")
	find(h, b, "na")
	srv := httptest.NewServer(NewMux(h))
	defer srv.Close()

	resp, err := srv.Client().Get(srv.URL + "/stats")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var s Stats
	if err := json.NewDecoder(resp.Body).Decode(&s); err != nil {
		t.Fatal(err)
	}
	if s.Online != 2 || s.Regions["eu"] != 1 || s.Waiting["na"] != 1 {
		t.Fatalf("stats = %+v", s)
	}
}
