package tui

import (
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/drfarr/ghost-duck/internal/proto"
)

func setup(t *testing.T) (*Model, chan proto.Msg) {
	t.Helper()
	out := make(chan proto.Msg, 64)
	m := newModel(Config{Region: "eu"}, out)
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

func TestFindCarriesRegion(t *testing.T) {
	m, out := setup(t)
	m.Update(serverMsg{Type: proto.Matched, Region: "eu"})
	if !strings.Contains(m.View(), "from Europe") {
		t.Error("partner's region not shown")
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	got := sent(out)
	if len(got) != 1 || got[0].Region != "eu" {
		t.Fatalf("find sent %+v, want region eu", got)
	}
}

func TestWaitingScreenShowsDuck(t *testing.T) {
	m, _ := setup(t)
	v := m.View()
	if !strings.Contains(v, "Looking for a stranger in Europe") {
		t.Error("waiting caption missing")
	}
	if !strings.Contains(v, "╭────╮") || !strings.Contains(v, "◕ ◕") {
		t.Error("duck not drawn on the waiting screen")
	}
	if !m.animating() {
		t.Error("waiting screen should animate")
	}
	for m.quacking() {
		m.Update(frameMsg{})
	}
	x := m.duckX
	m.Update(frameMsg{})
	if m.duckX == x {
		t.Error("duck did not move on a frame")
	}
}

func TestDuckTurnsAtTheEdge(t *testing.T) {
	m, _ := setup(t)
	for i := 0; i < 200; i++ {
		m.Update(frameMsg{})
	}
	if m.duckX < 0 || m.duckX > m.width-m.groupWidth() {
		t.Fatalf("duck walked off screen: x=%d", m.duckX)
	}
}

func TestGhostMessagesFadeAndVanish(t *testing.T) {
	out := make(chan proto.Msg, 64)
	m := newModel(Config{Linger: 10 * time.Second}, out)
	clock := time.Unix(1000, 0)
	m.now = func() time.Time { return clock }
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m.Update(serverMsg{Type: proto.Matched})
	m.Update(serverMsg{Type: proto.Text, Text: "boo"})

	if !m.animating() {
		t.Fatal("ghost messages should keep the animation running")
	}
	clock = clock.Add(9 * time.Second) // dissolving
	m.Update(frameMsg{})
	if len(m.lines) != 2 {
		t.Fatalf("message gone too early: %d lines", len(m.lines))
	}
	clock = clock.Add(2 * time.Second) // past linger
	m.Update(frameMsg{})
	if strings.Contains(m.View(), "boo") || len(m.lines) != 1 {
		t.Fatal("message did not vanish after linger")
	}
	if m.lines[0].who != sys {
		t.Fatal("system line should stay")
	}
	if m.animating() {
		t.Error("nothing left to animate, ticker should stop")
	}
}

func TestDissolveIsStableAndComplete(t *testing.T) {
	a := dissolve(7, "hello world", 0.5)
	if a != dissolve(7, "hello world", 0.5) {
		t.Fatal("dissolve should be deterministic")
	}
	if strings.TrimSpace(dissolve(7, "hello world", 1.0)) != "" {
		t.Fatal("fully dissolved text should be blank")
	}
	if dissolve(7, "hello world", 0) == "" {
		t.Fatal("undissolved text should remain")
	}
}

func TestDuckQuacksAndStandsStill(t *testing.T) {
	m, _ := setup(t)
	for !m.quacking() {
		m.Update(frameMsg{})
	}
	v := m.View()
	if !strings.Contains(strings.ToLower(v), "quack") {
		t.Fatal("no quack bubble while quacking")
	}
	x := m.duckX
	m.Update(frameMsg{})
	if m.quacking() && m.duckX != x {
		t.Error("duck should stand still while quacking")
	}
	for m.quacking() {
		m.Update(frameMsg{})
	}
	if strings.Contains(strings.ToLower(m.View()), "quack") {
		t.Error("bubble should disappear between quacks")
	}
}

func TestWaitingViewFitsWidth(t *testing.T) {
	m, _ := setup(t)
	for i := 0; i < 120; i++ {
		m.Update(frameMsg{})
		for _, l := range strings.Split(m.waitingView(), "\n") {
			if w := lipgloss.Width(l); w > m.width {
				t.Fatalf("frame %d: line %d cells wide, screen is %d", i, w, m.width)
			}
		}
	}
}

func TestWrappedLinesKeepTheirStyle(t *testing.T) {
	got := styleWrapped("Stranger has disconnected. Press Esc to find someone new.", 30, "",
		lipgloss.Style{}, lipgloss.NewStyle().Bold(true))
	lines := strings.Split(got, "\n")
	if len(lines) < 2 {
		t.Fatalf("expected wrapping at width 30, got %q", got)
	}
	for i, l := range lines {
		if w := lipgloss.Width(l); w > 30 {
			t.Errorf("line %d is %d cells wide", i, w)
		}
	}

	got = styleWrapped("a fairly long message that has to wrap", 20, "Stranger: ",
		lipgloss.NewStyle().Bold(true), lipgloss.NewStyle())
	lines = strings.Split(got, "\n")
	if !strings.HasPrefix(ansi.Strip(lines[0]), "Stranger: ") {
		t.Errorf("label missing from first line: %q", lines[0])
	}
	if len(lines) < 2 {
		t.Fatal("expected the message to wrap")
	}
}
