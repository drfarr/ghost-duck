package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/drfarr/ghost-duck/internal/proto"
)

func setup(t *testing.T) (*Model, chan proto.Msg) {
	t.Helper()
	out := make(chan proto.Msg, 64)
	m := newModel(out)
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	return m, out
}

func sent(out chan proto.Msg) []proto.Msg {
	var ms []proto.Msg
	for {
		select {
		case msg := <-out:
			ms = append(ms, msg)
		default:
			return ms
		}
	}
}

func typeText(m *Model, s string) {
	for _, r := range s {
		m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
}

func TestMatchedThenChat(t *testing.T) {
	m, out := setup(t)
	m.Update(serverMsg{Type: proto.Matched})
	if m.state != stateChatting {
		t.Fatalf("state = %v, want chatting", m.state)
	}

	typeText(m, "hey")
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})

	got := sent(out)
	if len(got) != 2 || got[0].Type != proto.Typing || !got[0].On || got[1].Type != proto.Text || got[1].Text != "hey" {
		t.Fatalf("sent %+v, want typing-on then msg \"hey\"", got)
	}
	if m.input.Value() != "" {
		t.Error("input not cleared after send")
	}

	m.Update(serverMsg{Type: proto.Typing, On: true})
	if !strings.Contains(m.View(), "Stranger is typing") {
		t.Error("typing indicator not shown")
	}
	m.Update(serverMsg{Type: proto.Text, Text: "hello!"})
	if strings.Contains(m.View(), "Stranger is typing") {
		t.Error("typing indicator not cleared by a message")
	}
	if !strings.Contains(m.View(), "hello!") {
		t.Error("stranger's message not shown")
	}
}

func TestEscNeedsConfirmWhileChatting(t *testing.T) {
	m, out := setup(t)
	m.Update(serverMsg{Type: proto.Matched})

	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if len(sent(out)) != 0 || m.state != stateChatting {
		t.Fatal("first Esc should only ask for confirmation")
	}
	if !strings.Contains(m.View(), "Esc again") {
		t.Error("confirmation prompt not shown")
	}

	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	got := sent(out)
	if len(got) != 1 || got[0].Type != proto.Find || m.state != stateWaiting {
		t.Fatalf("second Esc sent %+v, state %v; want find + waiting", got, m.state)
	}
}

func TestStrangerLeftThenEscFindsNew(t *testing.T) {
	m, out := setup(t)
	m.Update(serverMsg{Type: proto.Matched})
	m.Update(serverMsg{Type: proto.Left})
	if m.state != stateIdle || !strings.Contains(m.View(), "Stranger has disconnected") {
		t.Fatal("left was not shown")
	}

	typeText(m, "hello?")
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if len(sent(out)) != 0 {
		t.Fatal("messages must not be sent when nobody is there")
	}

	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	got := sent(out)
	if len(got) != 1 || got[0].Type != proto.Find {
		t.Fatalf("Esc after left sent %+v, want find", got)
	}
}

func TestStrangerTextIsSanitised(t *testing.T) {
	m, _ := setup(t)
	m.Update(serverMsg{Type: proto.Matched})
	m.Update(serverMsg{Type: proto.Text, Text: "\x1b]0;pwned\x07hi"})
	for _, l := range m.lines {
		if strings.ContainsRune(l.text, '\x1b') {
			t.Fatalf("escape character reached the transcript: %q", l.text)
		}
	}
}
