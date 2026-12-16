// Package tui is the terminal chat client.
package tui

import (
	"context"
	"fmt"
	"hash/fnv"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/drfarr/ghost-duck/internal/proto"
)

// Config is what the chat command needs.
type Config struct {
	Server string        // relay WebSocket URL
	Region string        // matching pool, already normalised
	Linger time.Duration // how long messages stay before fading away; 0 keeps them
}

const (
	typingIdle   = 2 * time.Second
	writeTimeout = 5 * time.Second
	frameEvery   = 120 * time.Millisecond

	// While waiting, the duck stops every quackEvery frames to quack for
	// quackFor frames (at frameEvery, about every 3s for 1.2s).
	quackEvery = 24
	quackFor   = 10

	// Ghost messages: solid for the first half of their life, then fade,
	// then dissolve over the last stretch.
	fadeFrom     = 0.5
	dissolveFrom = 0.85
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
	born time.Time
	id   uint32
}

// Messages fed into the Bubble Tea program.
type (
	serverMsg      proto.Msg
	connLostMsg    struct{ err error }
	typingCheckMsg struct{}
	frameMsg       struct{}
)

const (
	youHex      = "#5fafff"
	strangerHex = "#ff6b6b"
	duckHex     = "#f6a434"
)

var (
	titleStyle  = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(duckHex))
	dimStyle    = lipgloss.NewStyle().Faint(true)
	sysStyle    = lipgloss.NewStyle().Faint(true).Italic(true)
	warnStyle   = lipgloss.NewStyle().Foreground(lipgloss.Color("11"))
	bubbleStyle = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).
			BorderForeground(lipgloss.Color(duckHex)).Foreground(lipgloss.Color(duckHex)).
			Bold(true).Width(13).Padding(0, 1).Align(lipgloss.Center)
	bubbleW = lipgloss.Width(bubbleStyle.Render("quack"))

	quacks = []string{"quack!", "quack quack", "QUACK!", "quack?"}

	inputBox = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(lipgloss.Color("8")).Padding(0, 1)

	// Ghost message text fades from readable towards the background.
	textFrom = lipgloss.AdaptiveColor{Light: "#1a1a1a", Dark: "#e8e8e8"}
	textTo   = lipgloss.AdaptiveColor{Light: "#dcdcdc", Dark: "#3a3a3a"}
)

// Model is the chat screen. out is drained by a single writer goroutine so
// messages reach the server in the order they were queued.
type Model struct {
	cfg   Config
	out   chan<- proto.Msg
	now   func() time.Time
	dark  bool // terminal background, detected once before the UI starts
	vp    viewport.Model
	input textinput.Model
	lines []line
	ids   uint32

	state          state
	online, here   int
	strangerTyping bool
	typingSent     bool
	lastKey        time.Time
	confirmSkip    bool

	// animation
	ticking bool
	frame   int
	duckX   int
	duckDir int

	width, height int
	ready         bool
}

func newModel(cfg Config, out chan<- proto.Msg) *Model {
	in := textinput.New()
	in.Placeholder = "Type a message…"
	in.Prompt = "› "
	in.CharLimit = proto.MaxTextLen
	in.Focus()

	if cfg.Region == "" {
		cfg.Region = proto.AnyRegion
	}
	return &Model{cfg: cfg, out: out, now: time.Now, dark: true, input: in, state: stateWaiting, duckDir: 1}
}

func (m *Model) Init() tea.Cmd {
	m.ticking = true
	return tea.Batch(textinput.Blink, frameTick())
}

func frameTick() tea.Cmd {
	return tea.Tick(frameEvery, func(time.Time) tea.Msg { return frameMsg{} })
}

func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.layout()

	case tea.KeyMsg:
		cmd = m.key(msg)

	case serverMsg:
		m.fromServer(proto.Msg(msg))

	case connLostMsg:
		if m.state != stateOffline {
			m.state = stateOffline
			m.strangerTyping = false
			m.system("Lost connection to the relay. Press Ctrl+C to quit.")
		}

	case typingCheckMsg:
		if m.typingSent && m.now().Sub(m.lastKey) >= typingIdle {
			m.setTyping(false)
		}

	case frameMsg:
		m.ticking = false
		m.animate()

	default:
		m.input, cmd = m.input.Update(msg)
	}
	return m, tea.Batch(cmd, m.keepTicking())
}

// keepTicking schedules the next animation frame while anything is moving:
// the duck on the waiting screen, or ghost messages still fading.
func (m *Model) keepTicking() tea.Cmd {
	if m.ticking || !m.animating() {
		return nil
	}
	m.ticking = true
	return frameTick()
}

func (m *Model) animating() bool {
	if m.state == stateWaiting {
		return true
	}
	return m.cfg.Linger > 0 && m.hasGhosts()
}

func (m *Model) hasGhosts() bool {
	for _, l := range m.lines {
		if l.who != sys {
			return true
		}
	}
	return false
}

func (m *Model) animate() {
	m.frame++
	if m.state == stateWaiting && !m.quacking() {
		room := max(m.width-m.groupWidth(), 0)
		m.duckX += m.duckDir
		if m.duckX >= room {
			m.duckX, m.duckDir = room, -1
		} else if m.duckX <= 0 {
			m.duckX, m.duckDir = 0, 1
		}
	}
	if m.cfg.Linger > 0 && m.hasGhosts() {
		now := m.now()
		kept := m.lines[:0]
		for _, l := range m.lines {
			if l.who == sys || now.Sub(l.born) < m.cfg.Linger {
				kept = append(kept, l)
			}
		}
		m.lines = kept
		m.refresh()
	}
}

func (m *Model) key(k tea.KeyMsg) tea.Cmd {
	switch k.Type {
	case tea.KeyCtrlC:
		return tea.Quit
	case tea.KeyEsc:
		m.next()
		return nil
	case tea.KeyEnter:
		m.submit()
		return nil
	}

	m.confirmSkip = false
	before := m.input.Value()
	var cmd tea.Cmd
	m.input, cmd = m.input.Update(k)
	if m.state == stateChatting && m.input.Value() != before {
		m.lastKey = m.now()
		m.setTyping(m.input.Value() != "")
		return tea.Batch(cmd, tea.Tick(typingIdle, func(time.Time) tea.Msg { return typingCheckMsg{} }))
	}
	return cmd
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
		fallthrough
	case stateIdle:
		m.typingSent = false
		m.strangerTyping = false
		m.state = stateWaiting
		m.push(proto.Msg{Type: proto.Find, Region: m.cfg.Region})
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
	m.add(you, text)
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
		who := "a random stranger"
		if msg.Region != "" && msg.Region != proto.AnyRegion {
			who += " from " + proto.RegionName(msg.Region)
		}
		hint := " Say hi! Be kind."
		if m.cfg.Linger > 0 {
			hint = fmt.Sprintf(" Say hi! Messages vanish after %s.", short(m.cfg.Linger))
		}
		m.system("You're now chatting with " + who + "." + hint)
	case proto.Text:
		m.strangerTyping = false
		m.add(stranger, proto.Clean(msg.Text))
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
		m.online, m.here = msg.Count, msg.Here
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

func (m *Model) system(text string) { m.add(sys, text) }

func (m *Model) add(who speaker, text string) {
	m.ids++
	m.lines = append(m.lines, line{who: who, text: text, born: m.now(), id: m.ids})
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
	now := m.now()
	var b strings.Builder
	for i, l := range m.lines {
		if i > 0 {
			b.WriteByte('\n')
		}
		if l.who == sys {
			b.WriteString(styleWrapped(l.text, m.width, "", lipgloss.Style{}, sysStyle))
			continue
		}
		label, labelHex := "You: ", youHex
		if l.who == stranger {
			label, labelHex = "Stranger: ", strangerHex
		}
		labelStyle, textStyle, text := m.ghost(l, now, labelHex)
		b.WriteString(styleWrapped(text, m.width, label, labelStyle, textStyle))
	}
	m.vp.SetContent(b.String())
	m.vp.GotoBottom()
}

// styleWrapped wraps label+text to width as plain text first, then styles
// each line, so continuation lines keep their colour.
func styleWrapped(text string, width int, label string, labelStyle, textStyle lipgloss.Style) string {
	lines := strings.Split(ansi.Wrap(label+text, max(width, 1), ""), "\n")
	for i, ln := range lines {
		if i == 0 && label != "" && strings.HasPrefix(ln, label) {
			lines[i] = labelStyle.Render(label) + textStyle.Render(ln[len(label):])
			continue
		}
		lines[i] = textStyle.Render(ln)
	}
	return strings.Join(lines, "\n")
}

// ghost returns the styles and text for a chat line at its current age:
// solid, fading, or dissolving.
func (m *Model) ghost(l line, now time.Time, labelHex string) (labelStyle, textStyle lipgloss.Style, text string) {
	labelStyle = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color(labelHex))
	if m.cfg.Linger <= 0 {
		return labelStyle, lipgloss.NewStyle(), l.text
	}
	life := float64(now.Sub(l.born)) / float64(m.cfg.Linger)
	fade := clamp01((life - fadeFrom) / (dissolveFrom - fadeFrom))
	pick := func(c lipgloss.AdaptiveColor) string {
		if m.dark {
			return c.Dark
		}
		return c.Light
	}
	to := pick(textTo)
	labelStyle = labelStyle.Foreground(lipgloss.Color(lerpHex(labelHex, to, fade)))
	textStyle = lipgloss.NewStyle().Foreground(lipgloss.Color(lerpHex(pick(textFrom), to, fade)))

	text = l.text
	if life > dissolveFrom {
		text = dissolve(l.id, text, (life-dissolveFrom)/(1-dissolveFrom))
	}
	return labelStyle, textStyle, text
}

// dissolve blanks out a growing, stable subset of characters (p from 0 to 1),
// with a faint speck just before each one disappears.
func dissolve(id uint32, s string, p float64) string {
	rs := []rune(s)
	for i, r := range rs {
		if r == ' ' {
			continue
		}
		h := fnv.New32a()
		fmt.Fprintf(h, "%d:%d", id, i)
		v := float64(h.Sum32()%1000) / 1000
		switch {
		case v < p:
			rs[i] = ' '
		case v < p+0.12:
			rs[i] = '·'
		}
	}
	return string(rs)
}

// The duck is a little ghost. Its eyes look the way it is floating, its
// mouth opens when it quacks, and the speech bubble's tail points at the
// mouth row. The hem wiggles and the eyes blink now and then.
const (
	ghostRows     = 6
	ghostMouthRow = 3
	blinkEvery    = 40 // frames between blinks (about every 5s)
	blinkFor      = 2
)

var (
	duckW = lipgloss.Width("  ╭────╮  ")

	ghostStyle = lipgloss.NewStyle().Foreground(lipgloss.AdaptiveColor{Light: "#7a7a9e", Dark: "#d4d4f5"})
)

func duckRows(left bool, frame int, quacking bool) []string {
	eyes, mouth := "  ◕ ◕ ", "   ◡  "
	if left {
		eyes, mouth = " ◕ ◕  ", "  ◡   "
	}
	if frame%blinkEvery >= blinkEvery-blinkFor {
		eyes = strings.ReplaceAll(eyes, "◕", "-")
	}
	if quacking {
		mouth = strings.Replace(mouth, "◡", "o", 1)
	}
	hem := "╰╯╰╯╰╯╰╯"
	if frame/2%2 == 1 {
		hem = "╰╮╭╯╰╮╭╯"
	}
	rows := []string{
		"  ╭────╮  ",
		" ╭╯    ╰╮ ",
		" │" + eyes + "│ ",
		" │" + mouth + "│ ",
		" │      │ ",
		" " + hem + " ",
	}
	for i, r := range rows {
		rows[i] = ghostStyle.Render(r)
	}
	return rows
}

// groupWidth is the duck plus the gap and its speech bubble.
func (m *Model) groupWidth() int { return duckW + 1 + bubbleW }

func (m *Model) quacking() bool { return m.frame%quackEvery < quackFor }

func (m *Model) quack() string { return quacks[m.frame/quackEvery%len(quacks)] }

func (m *Model) waitingView() string {
	where := ""
	if m.cfg.Region != proto.AnyRegion {
		where = " in " + proto.RegionName(m.cfg.Region)
	}
	dots := strings.Repeat(".", m.frame/4%4)
	caption := dimStyle.Render(fmt.Sprintf("Looking for a stranger%s%-3s", where, dots))
	caption = lipgloss.PlaceHorizontal(m.width, lipgloss.Center, caption)

	if m.width < m.groupWidth() || m.vp.Height < ghostRows+3 {
		return lipgloss.Place(m.width, m.vp.Height, lipgloss.Left, lipgloss.Center, caption)
	}
	left := m.duckDir < 0 // facing left: bubble goes on the left
	x := min(max(m.duckX, 0), max(m.width-m.groupWidth(), 0))
	pad := strings.Repeat(" ", x)
	blank := strings.Repeat(" ", bubbleW)
	bubble := []string{blank, blank, blank}
	if m.quacking() {
		bubble = strings.Split(bubbleStyle.Render(m.quack()), "\n")
	}

	rows := duckRows(left, m.frame, m.quacking())
	top := ghostMouthRow - 1 // bubble's middle row lines up with the mouth
	for i, r := range rows {
		b, gap := blank, " "
		if j := i - top; j >= 0 && j < len(bubble) {
			b = bubble[j]
			if i == ghostMouthRow && m.quacking() {
				gap = "◂"
				if left {
					gap = "▸"
				}
				gap = titleStyle.Render(gap)
			}
		}
		if left {
			rows[i] = pad + b + gap + r
		} else {
			rows[i] = pad + r + gap + b
		}
	}
	duck := strings.Join(rows, "\n")
	if !m.quacking() && m.frame/2%2 == 0 { // a little float bob
		duck = "\n" + duck
	} else {
		duck += "\n"
	}
	return lipgloss.Place(m.width, m.vp.Height, lipgloss.Left, lipgloss.Center, duck+"\n\n"+caption)
}

func (m *Model) View() string {
	if !m.ready {
		return "Connecting…"
	}

	title := titleStyle.Render("ghost duck")
	if m.cfg.Region != proto.AnyRegion {
		title += dimStyle.Render(" · " + proto.RegionName(m.cfg.Region))
	}
	online := ""
	if m.online > 0 {
		online = fmt.Sprintf("%d online", m.online)
		if m.cfg.Region != proto.AnyRegion {
			online += fmt.Sprintf(" · %d in your pool", m.here)
		}
		online = dimStyle.Render(online)
	}
	gap := max(m.width-lipgloss.Width(title)-lipgloss.Width(online), 1)
	header := title + strings.Repeat(" ", gap) + online

	body := m.vp.View()
	if m.state == stateWaiting {
		body = m.waitingView()
	}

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
		body,
		status,
		inputBox.Width(max(m.width-2, 10)).Render(m.input.View()),
		dimStyle.Render(help),
	)
}

func clamp01(f float64) float64 { return min(max(f, 0), 1) }

func lerpHex(a, b string, t float64) string {
	var ar, ag, ab, br, bg, bb int
	fmt.Sscanf(a, "#%02x%02x%02x", &ar, &ag, &ab)
	fmt.Sscanf(b, "#%02x%02x%02x", &br, &bg, &bb)
	mix := func(x, y int) int { return x + int(float64(y-x)*t) }
	return fmt.Sprintf("#%02x%02x%02x", mix(ar, br), mix(ag, bg), mix(ab, bb))
}

func short(d time.Duration) string {
	if d%time.Minute == 0 {
		return fmt.Sprintf("%dm", int(d.Minutes()))
	}
	return fmt.Sprintf("%ds", int(d.Seconds()))
}

// Run connects to the relay and runs the chat UI until the user quits.
func Run(cfg Config) error {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	dialCtx, dialCancel := context.WithTimeout(ctx, 8*time.Second)
	conn, _, err := websocket.Dial(dialCtx, cfg.Server, nil)
	dialCancel()
	if err != nil {
		return fmt.Errorf("can't reach the relay at %s: %w", cfg.Server, err)
	}
	defer conn.CloseNow()

	out := make(chan proto.Msg, 64)
	out <- proto.Msg{Type: proto.Find, Region: cfg.Region}

	m := newModel(cfg, out)
	m.dark = lipgloss.HasDarkBackground()
	p := tea.NewProgram(m, tea.WithAltScreen())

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
