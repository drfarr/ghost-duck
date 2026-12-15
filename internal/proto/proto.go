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
	Type  string `json:"type"`
	Text  string `json:"text,omitempty"`
	On    bool   `json:"on,omitempty"`
	Count int    `json:"count,omitempty"`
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
