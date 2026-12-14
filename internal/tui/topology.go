package tui

import (
	"fmt"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/randyp2/trafficcontrol/internal/engine"
)

type diagramPoint struct{ x, y int }

// topology draws configured socket paths. Dots are an illustration of measured
// send activity, never evidence that an individual packet reached its target.
func (m *model) topology(width, height int) string {
	if len(m.streams) == 0 {
		return fit("Streams / topology: no streams configured", width)
	}
	graphHeight := max(1, height-3)
	stride := 4
	if width < 90 {
		stride = 2
	}
	visible := max(1, (graphHeight+1)/stride)
	first := max(0, min(m.selected-visible+1, len(m.streams)-visible))
	last := min(len(m.streams), first+visible)
	var body []string
	if width < 90 {
		body = m.compactTopology(width, first, last)
	} else {
		body = m.connectedTopology(width, graphHeight, first, last)
	}
	lines := []string{fit(m.styles.accent.Render("Streams / topology"), width)}
	for i := 0; i < graphHeight; i++ {
		line := ""
		if i < len(body) {
			line = body[i]
		}
		lines = append(lines, fit(line, width))
	}
	caption := fmt.Sprintf("%d-%d of %d streams / local generator", first+1, last, len(m.streams))
	if m.motionOff {
		caption += " / motion off"
	}
	lines = append(lines, m.styles.muted.Render(fit(caption, width)))
	lines = append(lines, m.styles.muted.Render(fit("Dots: sampled send activity, not delivery.", width)))
	return strings.Join(lines, "\n")
}

func (m *model) connectedTopology(width, height, first, last int) []string {
	grid := make([][]string, height)
	for y := range grid {
		grid[y] = make([]string, width)
		for x := range grid[y] {
			grid[y][x] = " "
		}
	}
	put := func(p diagramPoint, glyph string) {
		if p.y >= 0 && p.y < height && p.x >= 0 && p.x < width {
			grid[p.y][p.x] = glyph
		}
	}
	sourceW, streamW, targetW := 18, min(32, width/3-4), min(42, width/3)
	gap := (width - sourceW - streamW - targetW) / 2
	streamX := sourceW + gap
	targetX := width - targetW
	spineX := sourceW + gap/2
	rootY := 1 + (last-first-1)*2
	horizontal, vertical, arrow := "-", "|", ">"
	if !m.ascii {
		horizontal, vertical, arrow = "─", "│", "→"
	}
	for x := sourceW; x <= spineX; x++ {
		put(diagramPoint{x, rootY}, m.styles.border.Render(horizontal))
	}
	for y := 1; y <= 1+(last-first-1)*4; y++ {
		put(diagramPoint{spineX, y}, m.styles.border.Render(vertical))
	}
	rootJunction := "+"
	if !m.ascii {
		rootJunction = "┤"
	}
	put(diagramPoint{spineX, rootY}, m.styles.border.Render(rootJunction))
	for index := first; index < last; index++ {
		s := m.streams[index]
		y := 1 + (index-first)*4
		style := m.pathStyle(s)
		for x := spineX + 1; x < streamX; x++ {
			put(diagramPoint{x, y}, style.Render(horizontal))
		}
		junction := "+"
		if !m.ascii {
			junction = "├"
			if index == first {
				junction = "┌"
			}
			if index == last-1 {
				junction = "└"
			}
			if y == rootY {
				junction = "┼"
				if last-first == 1 {
					junction = horizontal
				}
			}
		}
		put(diagramPoint{spineX, y}, m.styles.border.Render(junction))
		put(diagramPoint{streamX - 1, y}, style.Render(arrow))
		for x := streamX + streamW; x < targetX; x++ {
			put(diagramPoint{x, y}, style.Render(horizontal))
		}
		put(diagramPoint{targetX - 1, y}, style.Render(arrow))
		// Skip the stream card itself when tracing the illustrative packet path.
		var path []diagramPoint
		for x := sourceW; x <= spineX; x++ {
			path = append(path, diagramPoint{x, rootY})
		}
		step := 1
		if y < rootY {
			step = -1
		}
		for row := rootY; row != y; {
			row += step
			path = append(path, diagramPoint{spineX, row})
		}
		for x := spineX + 1; x < streamX-1; x++ {
			path = append(path, diagramPoint{x, y})
		}
		for x := streamX + streamW; x < targetX-1; x++ {
			path = append(path, diagramPoint{x, y})
		}
		if pos, active := m.packetPosition(s, index, len(path)); active {
			put(path[pos], m.styles.accent.Render(m.packetGlyph()))
		}
		if s.snapshot.Status == engine.StreamStatusFailed {
			put(diagramPoint{targetX - 2, y}, m.styles.bad.Render("x"))
		}
	}
	rows := make([]string, height)
	for i := range grid {
		rows[i] = strings.Join(grid[i], "")
	}
	place := func(x, y int, block string, blockWidth int) {
		for i, line := range strings.Split(block, "\n") {
			if y+i >= 0 && y+i < height {
				rows[y+i] = ansi.Cut(rows[y+i], 0, x) + fit(line, blockWidth) + ansi.Cut(rows[y+i], x+blockWidth, width)
			}
		}
	}
	place(0, rootY-1, m.box("LOCAL ENGINE", "TrafficControl", sourceW, 3), sourceW)
	for index := first; index < last; index++ {
		s := m.streams[index]
		name := clean(s.config.Name)
		body := m.pathStyle(s).Render(m.streamActivity(s))
		if index == m.selected {
			name = "> " + name
			body = m.styles.selected.Render(fit(m.streamActivity(s), streamW-4))
		}
		row := (index - first) * 4
		place(streamX, row, m.box(name, body, streamW, 3), streamW)
		place(targetX, row, m.box(strings.ToUpper(string(s.config.Protocol))+" target", clean(s.config.Target), targetW, 3), targetW)
	}
	return rows
}

func (m *model) compactTopology(width, first, last int) []string {
	var rows []string
	for index := first; index < last; index++ {
		s := m.streams[index]
		name := "  " + clean(s.config.Name)
		if index == m.selected {
			name = "> " + clean(s.config.Name)
		}
		label := fit(name, max(10, width/3)) + " " + m.streamActivity(s)
		if index == m.selected {
			label = m.styles.selected.Render(fit(label, width))
		}
		rows = append(rows, label)
		path := []string{"-", "-", "-", "-", "-", "-", "-", ">"}
		if !m.ascii {
			path = []string{"─", "─", "─", "─", "─", "─", "─", "→"}
		}
		if pos, active := m.packetPosition(s, index, len(path)-1); active {
			path[pos] = m.packetGlyph()
		}
		if s.snapshot.Status == engine.StreamStatusFailed {
			path[len(path)-2] = "x"
		}
		rows = append(rows, "  local "+m.pathStyle(s).Render(strings.Join(path, ""))+" "+strings.ToUpper(string(s.config.Protocol))+" "+clean(s.config.Target))
	}
	return rows
}

func (m *model) packetGlyph() string {
	if m.ascii {
		return "o"
	}
	return "●"
}

func (m *model) packetPosition(s streamView, index, length int) (int, bool) {
	if length <= 0 || m.motionOff || m.done || m.stopping || m.startedAt.IsZero() || s.sent <= 0 || s.sample.PacketsSent == 0 {
		return 0, false
	}
	if s.snapshot.Status != engine.StreamStatusRunning && s.snapshot.Status != engine.StreamStatusPaused {
		return 0, false
	}
	if s.snapshot.Status == engine.StreamStatusPaused && (s.sample.Status != engine.StreamStatusPaused || s.sample.PacketsSent <= s.pauseSent) {
		return 0, false
	}
	age := m.now.Sub(s.sample.CapturedAt)
	if age < 0 || age > 2*time.Second {
		return 0, false
	}
	const period = 2 * time.Second
	phase := (max(0, m.now.Sub(m.startedAt)) + time.Duration(index%8)*250*time.Millisecond) % period
	return min(length-1, int(float64(phase)/float64(period)*float64(length))), true
}

func (m *model) pathStyle(s streamView) lipgloss.Style {
	switch s.snapshot.Status {
	case engine.StreamStatusFailed:
		return m.styles.bad
	case engine.StreamStatusRunning:
		return m.styles.accent
	case engine.StreamStatusPaused:
		return m.styles.warn
	default:
		return m.styles.muted
	}
}

func (m *model) streamActivity(s streamView) string {
	state := string(s.snapshot.Status)
	if state == "" {
		state = "connecting"
	}
	rate := s.sent
	if state == "stopped" || state == "failed" {
		rate = 0
	}
	if s.snapshot.Status == engine.StreamStatusPaused && s.sample.Status == engine.StreamStatusPaused && s.sample.PacketsSent > s.pauseSent && rate > 0 {
		state = "draining"
	}
	return state + " " + compact(rate) + "/s"
}
