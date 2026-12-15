// Package proto defines the JSON messages exchanged between the stranger
// client and the relay server over a WebSocket.
package proto

import (
	"strings"
	"unicode"
)

// Message types sent by the client.
const (
	Find   = "find"   // leave any current chat and queue for a new stranger
	Skip   = "skip"   // leave the current chat without queueing
	Text   = "msg"    // a chat message (also relayed server -> client)
	Typing = "typing" // typing indicator on/off (also relayed server -> client)
)

// Message types sent by the server.
const (
	Waiting = "waiting" // queued, no stranger yet
	Matched = "matched" // paired with a stranger
	Left    = "left"    // the stranger left the chat
	Online  = "online"  // number of connected users
	Error   = "error"   // something the client sent was rejected
)

// MaxTextLen is the longest chat message, in runes, the server will relay.
const MaxTextLen = 1000

// Msg is the single envelope used for every message in both directions.
type Msg struct {
	Type   string `json:"type"`
	Text   string `json:"text,omitempty"`
	On     bool   `json:"on,omitempty"`
	Count  int    `json:"count,omitempty"`  // online: everyone connected
	Here   int    `json:"here,omitempty"`   // online: people you could be matched with
	Region string `json:"region,omitempty"` // find: matching pool to join
}

// AnyRegion matches with everyone, whatever region they picked.
const AnyRegion = "any"

// Regions are the matching pools, in display order, with human names.
var Regions = []struct{ Code, Name string }{
	{"any", "Anywhere"},
	{"eu", "Europe"},
	{"na", "North America"},
	{"sa", "South America"},
	{"asia", "Asia"},
	{"africa", "Africa"},
	{"oceania", "Oceania"},
}

var regionAliases = map[string]string{
	"":       "any",
	"all":    "any",
	"world":  "any",
	"europe": "eu",
	"uk":     "eu",
	"gb":     "eu",
	"us":     "na",
	"usa":    "na",
	"ca":     "na",
	"latam":  "sa",
	"as":     "asia",
	"af":     "africa",
	"oc":     "oceania",
	"au":     "oceania",
	"nz":     "oceania",
}

// NormalizeRegion maps user input (case-insensitive, with a few aliases such
// as "us" or "uk") to a region code. ok is false for unknown regions.
func NormalizeRegion(s string) (code string, ok bool) {
	s = strings.ToLower(strings.TrimSpace(s))
	if a, found := regionAliases[s]; found {
		s = a
	}
	for _, r := range Regions {
		if r.Code == s {
			return s, true
		}
	}
	return "", false
}

// RegionName returns the display name for a region code.
func RegionName(code string) string {
	for _, r := range Regions {
		if r.Code == code {
			return r.Name
		}
	}
	return code
}

// Clean makes untrusted text safe to print in a terminal: newlines and tabs
// become spaces, every other control character (including ESC, so no ANSI
// escape sequences) is dropped, and surrounding space is trimmed.
func Clean(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case r == '\n' || r == '\r' || r == '\t':
			b.WriteRune(' ')
		case unicode.IsControl(r):
			// drop
		default:
			b.WriteRune(r)
		}
	}
	return strings.TrimSpace(b.String())
}
