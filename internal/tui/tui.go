// Package tui is the terminal chat client.
package tui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/drfarr/ghost-duck/internal/proto"
)

const (
	typingIdle   = 2 * time.Second
	writeTimeout = 5 * time.Second
)

type state int

const (
	stateWaiting  state = iota // queued for a stranger
	stateChatting              // paired
	stateIdle                  // stranger left; Esc to find another
	stateOffline               // lost the server
)

type speaker int

const (
	sys speaker = iota
	you
	stranger
)

type line struct {
	who  speaker
	text string
}

// Messages fed into the Bubble Tea program.
type (
	serverMsg      proto.Msg
	connLostMsg    struct{ err error }
	typingCheckMsg struct{}
)

var (
	titleStyle    = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("13"))
	dimStyle      = lipgloss.NewStyle().Faint(true)
	sysStyle      = lipgloss.NewStyle().Faint(true).Italic(true)
	youStyle      = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("12"))
	strangerStyle = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("9"))
	warnStyle     = lipgloss.NewStyle().Foreground(lipgloss.Color("11"))
	inputBox      = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(lipgloss.Color("8")).Padding(0, 1)
)

// Model is the chat screen. out is drained by a single writer goroutine so
// messages reach the server in the order they were queued.
type Model struct {
	out   chan<- proto.Msg
	vp    viewport.Model
	input textinput.Model
	lines []line

	state          state
	online         int
	strangerTyping bool
	typingSent     bool
	lastKey        time.Time
	confirmSkip    bool

	width, height int
	ready         bool
}

func newModel(out chan<- proto.Msg) *Model {
	in := textinput.New()
	in.Placeholder = "Type a message…"
	in.Prompt = "› "
	in.CharLimit = proto.MaxTextLen
	in.Focus()

	m := &Model{out: out, input: in, state: stateWaiting}
	m.system("Looking for a stranger…")
	return m
}

func (m *Model) Init() tea.Cmd { return textinput.Blink }

func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.layout()
		return m, nil

	case tea.KeyMsg:
		return m.key(msg)

	case serverMsg:
		m.fromServer(proto.Msg(msg))
		return m, nil

	case connLostMsg:
		if m.state != stateOffline {
			m.state = stateOffline
			m.strangerTyping = false
			m.system("Lost connection to the server. Press Ctrl+C to quit.")
		}
		return m, nil

	case typingCheckMsg:
		if m.typingSent && time.Since(m.lastKey) >= typingIdle {
			m.setTyping(false)
		}
		return m, nil
	}

	var cmd tea.Cmd
	m.input, cmd = m.input.Update(msg)
	return m, cmd
}

func (m *Model) key(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch k.Type {
	case tea.KeyCtrlC:
		return m, tea.Quit
	case tea.KeyEsc:
		m.next()
		return m, nil
	case tea.KeyEnter:
		m.submit()
		return m, nil
	}

	m.confirmSkip = false
	before := m.input.Value()
	var cmd tea.Cmd
	m.input, cmd = m.input.Update(k)
	if m.state == stateChatting && m.input.Value() != before {
		m.lastKey = time.Now()
		m.setTyping(m.input.Value() != "")
		return m, tea.Batch(cmd, tea.Tick(typingIdle, func(time.Time) tea.Msg { return typingCheckMsg{} }))
	}
	return m, cmd
}

// next handles Esc: press twice to leave a chat, once to find a new stranger
// after the last one left.
func (m *Model) next() {
	switch m.state {
	case stateChatting:
		if !m.confirmSkip {
			m.confirmSkip = true
			return
		}
		m.confirmSkip = false
		m.system("You left the chat.")
		fallthrough
	case stateIdle:
		m.typingSent = false
		m.strangerTyping = false
		m.state = stateWaiting
		m.push(proto.Msg{Type: proto.Find})
		m.system("Looking for a stranger…")
	}
}

func (m *Model) submit() {
	text := proto.Clean(m.input.Value())
	if text == "" || m.state != stateChatting {
		return
	}
	m.confirmSkip = false
	m.typingSent = false // the stranger's client clears the indicator on a message
	m.push(proto.Msg{Type: proto.Text, Text: text})
	m.add(line{who: you, text: text})
	m.input.Reset()
}

func (m *Model) fromServer(msg proto.Msg) {
	switch msg.Type {
	case proto.Waiting:
		m.state = stateWaiting
	case proto.Matched:
		m.state = stateChatting
		m.confirmSkip = false
		m.strangerTyping = false
		m.lines = nil
		m.system("You're now chatting with a random stranger. Say hi! Be kind.")
	case proto.Text:
		m.strangerTyping = false
		m.add(line{who: stranger, text: proto.Clean(msg.Text)})
	case proto.Typing:
		m.strangerTyping = msg.On
	case proto.Left:
		if m.state == stateChatting {
			m.state = stateIdle
			m.confirmSkip = false
			m.strangerTyping = false
			m.typingSent = false
			m.system("Stranger has disconnected. Press Esc to find someone new.")
		}
	case proto.Online:
		m.online = msg.Count
	case proto.Error:
		m.system("⚠ " + proto.Clean(msg.Text))
	}
}

func (m *Model) setTyping(on bool) {
	if on == m.typingSent {
		return
	}
	m.typingSent = on
	m.push(proto.Msg{Type: proto.Typing, On: on})
}

func (m *Model) push(msg proto.Msg) {
	select {
	case m.out <- msg:
	default: // writer is stuck; the connection is about to be reported lost
	}
}

func (m *Model) system(text string) { m.add(line{who: sys, text: text}) }

func (m *Model) add(l line) {
	m.lines = append(m.lines, l)
	m.refresh()
}

func (m *Model) layout() {
	// header + status + input box (3) + help
	h := max(m.height-6, 1)
	if !m.ready {
		m.vp = viewport.New(m.width, h)
		m.ready = true
	} else {
		m.vp.Width, m.vp.Height = m.width, h
	}
	m.input.Width = max(m.width-8, 10)
	m.refresh()
}

func (m *Model) refresh() {
	if !m.ready {
		return
	}
	wrap := lipgloss.NewStyle().Width(m.width)
	var b strings.Builder
	for i, l := range m.lines {
		if i > 0 {
			b.WriteByte('\n')
		}
		switch l.who {
		case sys:
			b.WriteString(wrap.Render(sysStyle.Render(l.text)))
		case you:
			b.WriteString(wrap.Render(youStyle.Render("You: ") + l.text))
		case stranger:
			b.WriteString(wrap.Render(strangerStyle.Render("Stranger: ") + l.text))
		}
	}
	m.vp.SetContent(b.String())
	m.vp.GotoBottom()
}

func (m *Model) View() string {
	if !m.ready {
		return "Connecting…"
	}

	title := titleStyle.Render("ghost duck")
	online := ""
	if m.online > 0 {
		online = dimStyle.Render(fmt.Sprintf("%d online", m.online))
	}
	gap := max(m.width-lipgloss.Width(title)-lipgloss.Width(online), 1)
	header := title + strings.Repeat(" ", gap) + online

	status := ""
	switch {
	case m.confirmSkip:
		status = warnStyle.Render("Press Esc again to leave this chat.")
	case m.strangerTyping:
		status = dimStyle.Render("Stranger is typing…")
	}

	var help string
	switch m.state {
	case stateChatting:
		help = "enter send · esc next stranger · ctrl+c quit"
	case stateIdle:
		help = "esc new stranger · ctrl+c quit"
	default:
		help = "ctrl+c quit"
	}

	return lipgloss.JoinVertical(lipgloss.Left,
		header,
		m.vp.View(),
		status,
		inputBox.Width(max(m.width-2, 10)).Render(m.input.View()),
		dimStyle.Render(help),
	)
}

// Run connects to the relay at server and runs the chat UI until the user quits.
func Run(server string) error {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	dialCtx, dialCancel := context.WithTimeout(ctx, 5*time.Second)
	conn, _, err := websocket.Dial(dialCtx, server, nil)
	dialCancel()
	if err != nil {
		return fmt.Errorf("can't reach the relay at %s: %w\nStart one with: ghostduck serve", server, err)
	}
	defer conn.CloseNow()

	out := make(chan proto.Msg, 64)
	out <- proto.Msg{Type: proto.Find}

	p := tea.NewProgram(newModel(out), tea.WithAltScreen())

	go func() {
		for {
			var msg proto.Msg
			if err := wsjson.Read(ctx, conn, &msg); err != nil {
				p.Send(connLostMsg{err})
				return
			}
			p.Send(serverMsg(msg))
		}
	}()

	go func() {
		for {
			select {
			case msg := <-out:
				wctx, wcancel := context.WithTimeout(ctx, writeTimeout)
				err := wsjson.Write(wctx, conn, msg)
				wcancel()
				if err != nil {
					p.Send(connLostMsg{err})
					return
				}
			case <-ctx.Done():
				return
			}
		}
	}()

	_, err = p.Run()
	_ = conn.Close(websocket.StatusNormalClosure, "bye")
	return err
}
