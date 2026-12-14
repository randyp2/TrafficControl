package tui

import (
	"fmt"
	"math"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/randyp2/trafficcontrol/internal/engine"
	"github.com/randyp2/trafficcontrol/internal/scenario"
)

func (m *model) View() tea.View {
	view := tea.NewView(m.frame())
	view.AltScreen = true
	if m.styles.color {
		view.BackgroundColor = lipgloss.Color("#1a1b26")
		view.ForegroundColor = lipgloss.Color("#c0caf5")
	}
	return view
}

func (m *model) frame() string {
	if m.width <= 0 || m.height <= 0 {
		return "Starting dashboard..."
	}
	if m.width < 48 || m.height < 16 {
		return m.canvas("Terminal too small: need 48 columns x 16 rows.\nResize to continue. q: stop and summarize")
	}
	w := m.width - 2
	viewLabel := "metrics"
	if m.metrics {
		viewLabel = "topology"
	}
	footer := m.styles.muted.Render("up/down select   p pause/resume   e rate   enter details   v " + viewLabel + "   a motion   ? help   q stop")
	if m.done {
		footer = m.styles.accent.Render("Run finished. up/down select   enter details   v " + viewLabel + "   q exit + summary")
	}
	if m.width < 100 && !m.done {
		footer = m.styles.muted.Render("j/k select  p pause  e rate  enter details  v " + viewLabel + "  ? help  q stop")
	}
	if m.width < 80 {
		footer = m.styles.muted.Render("j/k  p pause  e rate  v view  ? help  q quit")
	}
	if m.help || m.details || m.editor != nil {
		title := "Keyboard & metrics"
		if m.details {
			title = "Selected stream"
		}
		if m.editor != nil {
			title = "Edit target rate"
		}
		lines := m.modalLines()
		offset := min(m.scroll, max(0, len(lines)-max(1, m.height-8)))
		body := strings.Join(lines[offset:], "\n")
		footer = m.styles.muted.Render("up/down scroll   esc back   q stop + summary")
		if m.editor != nil {
			footer = m.styles.muted.Render("enter apply   esc cancel   ctrl-u clear")
			if m.pending != nil {
				footer = m.styles.warn.Render("Applying... Ctrl-C stops the run")
			}
		}
		return m.canvas(strings.Join([]string{m.header(w), "", m.box(title, body, w, m.height-6), "", footer}, "\n"))
	}
	if m.width >= 118 && m.height >= 32 {
		middleH := max(10, (m.height-13)*55/100)
		bottomH := m.height - 13 - middleH
		var middle string
		if m.metrics {
			left := (w - 1) * 55 / 100
			right := w - left - 1
			middle = lipgloss.JoinHorizontal(lipgloss.Top,
				m.box("Streams", m.streamTable(left-4, middleH-2), left, middleH), " ",
				m.box(m.selectedName()+" / sent per second", m.chart(right-4, middleH-2), right, middleH))
		} else {
			middle = m.topology(w, middleH)
		}
		timelineW := (w - 1) * 64 / 100
		bottom := lipgloss.JoinHorizontal(lipgloss.Top,
			m.box("Scenario timeline", m.timeline(timelineW-4, bottomH-2), timelineW, bottomH), " ",
			m.box("Upcoming / activity", m.eventList(w-timelineW-5, bottomH-2), w-timelineW-1, bottomH))
		return m.canvas(strings.Join([]string{m.header(w), "", m.cards(w), "", middle, "", bottom, "", footer}, "\n"))
	}
	// Narrow terminals collapse the topology to stream-to-target paths.
	if !m.metrics && m.height < 20 {
		return m.canvas(strings.Join([]string{m.header(w), "", m.compactTotals(w), "", m.topology(w, m.height-7), "", footer}, "\n"))
	}
	tableH := max(5, (m.height-10)*60/100)
	if !m.metrics {
		tableH = max(5, (m.height-10)*70/100)
	}
	eventH := m.height - 9 - tableH
	var primary string
	if m.metrics {
		primary = m.box("Streams", m.streamTable(w-4, tableH-2), w, tableH)
	} else {
		primary = m.topology(w, tableH)
	}
	return m.canvas(strings.Join([]string{
		m.header(w), "", m.compactTotals(w), "",
		primary,
		m.box("Upcoming / activity", m.eventList(w-4, eventH-2), w, eventH), "", footer,
	}, "\n"))
}

func (m *model) canvas(content string) string {
	lines := strings.Split(content, "\n")
	var out []string
	for i := 0; i < m.height; i++ {
		line := ""
		if i < len(lines) {
			line = lines[i]
		}
		if i == m.height-1 && m.notice != "" {
			style := m.styles.good
			if m.noticeError {
				style = m.styles.warn
			} else if m.pending != nil {
				style = m.styles.accent
			}
			line = style.Render(m.notice)
		}
		out = append(out, " "+fit(line, max(0, m.width-2))+" ")
	}
	return strings.Join(out, "\n")
}

func (m *model) header(width int) string {
	status, style := "RUNNING", m.styles.good
	switch {
	case m.stopping && !m.done:
		status, style = "STOPPING", m.styles.warn
	case m.err != nil:
		status, style = "FAILED", m.styles.bad
	case m.done:
		status, style = "FINISHED", m.styles.blue
	case m.startedAt.IsZero():
		status, style = "CONNECTING", m.styles.warn
	}
	name := clean(m.scenario.Name)
	if name == "" {
		name = "untitled"
	}
	left := m.styles.accent.Bold(m.styles.color).Render("trafficcontrol") + "  " + fit(name, min(24, max(8, width-38))) + "  " + style.Render(status)
	right := clock(m.elapsed().Seconds())
	if m.end > 0 {
		right += " / " + clock(m.end.Seconds())
	}
	if width >= 100 {
		if upcoming := m.upcoming(); len(upcoming) > 0 {
			right = "next in " + m.styles.warn.Render(clock(math.Ceil((upcoming[0].At - m.elapsed()).Seconds()))) + "   " + right
		}
	}
	return fit(left, max(0, width-ansi.StringWidth(right)-2)) + "  " + m.styles.muted.Render(right)
}

func (m *model) totals() (generated, sent, dropped float64, countGenerated, countSent, countDropped, bytes uint64) {
	for _, s := range m.streams {
		generated += s.generated
		sent += s.sent
		dropped += s.dropped
		countGenerated += s.snapshot.PacketsGenerated
		countSent += s.snapshot.PacketsSent
		countDropped += s.snapshot.PacketsDropped
		bytes += s.snapshot.BytesSent
	}
	return
}

func (m *model) cards(width int) string {
	gen, sent, dropped, genTotal, sentTotal, dropTotal, bytes := m.totals()
	var running, paused, stopped, failed int
	for _, s := range m.streams {
		switch s.snapshot.Status {
		case engine.StreamStatusRunning:
			running++
		case engine.StreamStatusPaused:
			paused++
		case engine.StreamStatusStopped:
			stopped++
		case engine.StreamStatusFailed:
			failed++
		}
	}
	cardW := (width - 3) / 4
	values := []string{
		m.styles.text.Bold(m.styles.color).Render(compact(gen)+"/s") + "\n" + m.styles.muted.Render(compact(float64(genTotal))+" total payloads"),
		m.styles.good.Bold(m.styles.color).Render(compact(sent)+"/s") + "\n" + m.styles.muted.Render(compact(float64(sentTotal))+" sent / "+compact(float64(bytes))+" B"),
		m.styles.warn.Bold(m.styles.color).Render(compact(dropped)+"/s") + "\n" + m.styles.muted.Render(compact(float64(dropTotal))+" total / simulated"),
		m.styles.text.Bold(m.styles.color).Render(fmt.Sprintf("%d running / %d paused", running, paused)) + "\n" + m.styles.muted.Render(fmt.Sprintf("%d stopped / %d failed", stopped, failed)),
	}
	titles := []string{"GENERATED", "SENT", "INTENTIONAL DROPS", "STREAMS"}
	var cards []string
	for i := range titles {
		cw := cardW
		if i == 3 {
			cw = width - 3 - cardW*3
		}
		cards = append(cards, m.box(titles[i], "\n"+values[i], cw, 5))
		if i != 3 {
			cards = append(cards, " ")
		}
	}
	return lipgloss.JoinHorizontal(lipgloss.Top, cards...)
}

func (m *model) compactTotals(width int) string {
	g, s, d, _, _, _, _ := m.totals()
	return fit(m.styles.accent.Render("GEN "+compact(g)+"/s")+"  "+m.styles.good.Render("SENT "+compact(s)+"/s")+"  "+m.styles.warn.Render("DROP "+compact(d)+"/s"), width)
}

func (m *model) selectedName() string {
	if len(m.streams) == 0 {
		return "No streams"
	}
	return clean(m.streams[m.selected].config.Name)
}

func (m *model) streamTable(width, height int) string {
	if len(m.streams) == 0 {
		return "No streams configured."
	}
	wide := width >= 65
	nameW := max(8, min(18, width-43))
	header := fit("NAME", nameW) + " " + fit("STATE", 7) + " " + fit("TARGET/s", 9) + " " + fit("SENT/s", 9)
	if wide {
		nameW = max(8, width-56)
		header = fit("NAME", nameW) + " " + fit("NET", 3) + " " + fit("STATE", 7) + " " + fit("TARGET/s", 8) + " " + fit("SENT/s", 8) + " " + fit("LOSS", 5) + " " + "DELAY"
	}
	lines := []string{m.styles.muted.Render("  " + header)}
	visible := max(1, height-2)
	first := max(0, min(m.selected-visible+1, len(m.streams)-visible))
	for i := first; i < min(len(m.streams), first+visible); i++ {
		s := m.streams[i]
		status := string(s.snapshot.Status)
		if status == "" {
			status = "waiting"
		}
		row := fit(clean(s.config.Name), nameW) + " " + fit(status, 7) + " " + fit(compact(float64(s.snapshot.TargetRate)), 9) + " " + fit(compact(s.sent), 9)
		if wide {
			row = fit(clean(s.config.Name), nameW) + " " + fit(strings.ToUpper(string(s.config.Protocol)), 3) + " " + fit(status, 7) + " " + fit(compact(float64(s.snapshot.TargetRate)), 8) + " " + fit(compact(s.sent), 8) + " " + fit(fmt.Sprintf("%.1f%%", s.snapshot.LossPercent), 5) + " " + delayLabel(s.snapshot)
		}
		marker := "  "
		if i == m.selected {
			marker = "> "
			row = m.styles.selected.Render(fit(row, width-2))
		} else if status == "failed" {
			row = m.styles.bad.Render(row)
		}
		lines = append(lines, marker+row)
	}
	if height >= 3 {
		lines = append(lines, m.styles.muted.Render(fmt.Sprintf("%d-%d of %d / enter: details", first+1, min(len(m.streams), first+visible), len(m.streams))))
	}
	return strings.Join(lines, "\n")
}

func delayLabel(s engine.StreamSnapshot) string {
	if s.Latency == 0 {
		return "none"
	}
	label := s.Latency.String()
	if s.Jitter > 0 {
		label += " +/-" + s.Jitter.String()
	}
	return label
}

func (m *model) chart(width, height int) string {
	if len(m.streams) == 0 {
		return "Waiting for streams."
	}
	s := m.streams[m.selected]
	lines := []string{m.styles.muted.Render(strings.ToUpper(string(s.config.Protocol)) + " > " + clean(s.config.Target))}
	if len(s.history) == 0 {
		return strings.Join(append(lines, "", "Waiting for the first rate sample..."), "\n")
	}
	cols, rows := max(1, width-7), max(2, height-4)
	ceiling := float64(s.snapshot.TargetRate)
	for _, point := range s.history {
		ceiling = max(ceiling, point.sent)
	}
	ceiling = max(1, ceiling*1.15)
	for row := 0; row < rows; row++ {
		var cells strings.Builder
		threshold := ceiling * float64(rows-row-1) / float64(rows)
		for col := 0; col < cols; col++ {
			at := m.now.Add(-60*time.Second + time.Duration(float64(col+1)/float64(cols)*float64(60*time.Second)))
			value, exists := historyAt(s.history, at)
			glyph := " "
			if exists && value > threshold {
				glyph = "|"
				if !m.ascii {
					glyph = "\u2588"
				}
				glyph = m.styles.accent.Render(glyph)
			} else if float64(s.snapshot.TargetRate) >= threshold && float64(s.snapshot.TargetRate) < threshold+ceiling/float64(rows) {
				glyph = m.styles.muted.Render("-")
			}
			cells.WriteString(glyph)
		}
		label := ""
		if row == 0 {
			label = compact(ceiling)
		} else if row == rows-1 {
			label = "0"
		}
		lines = append(lines, m.styles.muted.Render(fit(label, 6))+" "+cells.String())
	}
	lines = append(lines, m.styles.muted.Render(fit("       -60s", max(0, width-3))+"now"))
	lines = append(lines, m.styles.muted.Render("sent/s / dashed: current target "+compact(float64(s.snapshot.TargetRate))))
	return strings.Join(lines, "\n")
}

func historyAt(history []ratePoint, at time.Time) (float64, bool) {
	for i := len(history) - 1; i >= 0; i-- {
		if !history[i].at.After(at) {
			return history[i].sent, at.Sub(history[i].at) <= 2*time.Second
		}
	}
	return 0, false
}

func (m *model) timeline(width, height int) string {
	horizon := m.end
	if horizon == 0 && len(m.events) > 0 {
		horizon = m.events[len(m.events)-1].At
	}
	horizon = max(horizon, m.elapsed(), time.Second)
	progress := min(1, float64(m.elapsed())/float64(horizon))
	caption := "Open-ended / schedule below"
	progressLine := m.styles.muted.Render("No scheduled finish / stop with q")
	if m.end > 0 {
		caption = fmt.Sprintf("%.0f%% / %s remaining", progress*100, clock((m.end - m.elapsed()).Seconds()))
		progressLine = m.progress(width, progress)
	}
	lines := []string{m.styles.muted.Render(caption), progressLine, ""}
	trackW := max(1, width-15)
	for i := 0; i < min(len(m.streams), max(0, height-5)); i++ {
		s := m.streams[i]
		cells := make([]string, trackW)
		for j := range cells {
			cells[j] = m.styles.border.Render("-")
		}
		for _, event := range m.events {
			if event.Stream != s.config.Name {
				continue
			}
			pos := min(trackW-1, int(float64(event.At)/float64(horizon)*float64(trackW-1)))
			glyph, style := eventMarker(event, m.styles)
			cells[pos] = style.Render(glyph)
		}
		pos := min(trackW-1, int(progress*float64(trackW-1)))
		cells[pos] = m.styles.text.Render("|")
		lines = append(lines, fit(clean(s.config.Name), 13)+"  "+strings.Join(cells, ""))
	}
	lines = append(lines, m.styles.muted.Render(fit("0:00", max(0, width-5))+clock(horizon.Seconds())))
	lines = append(lines, m.styles.muted.Render("r rate  l latency  j jitter  % loss  p pause  > resume  x stop"))
	return strings.Join(lines, "\n")
}

func eventMarker(event scenario.Event, t theme) (string, lipgloss.Style) {
	switch event.Action {
	case scenario.ActionSetRate:
		return "r", t.accent
	case scenario.ActionSetLatency:
		return "l", t.purple
	case scenario.ActionSetJitter:
		return "j", t.purple
	case scenario.ActionSetLoss:
		return "%", t.warn
	case scenario.ActionPause:
		return "p", t.warn
	case scenario.ActionResume:
		return ">", t.good
	default:
		return "x", t.muted
	}
}

func eventLabel(e scenario.Event) string {
	name := clean(e.Stream)
	switch e.Action {
	case scenario.ActionSetRate:
		return name + " rate > " + compact(float64(e.Rate)) + "/s"
	case scenario.ActionSetLatency:
		return name + " latency > " + e.Latency.String()
	case scenario.ActionSetJitter:
		return name + " jitter > +/-" + e.Jitter.String()
	case scenario.ActionSetLoss:
		return fmt.Sprintf("%s loss > %.1f%%", name, e.LossPercent)
	default:
		return string(e.Action) + " " + name
	}
}

func (m *model) eventList(width, height int) string {
	var lines []string
	if m.startedAt.IsZero() && !m.done {
		return "Connecting streams...\nThe scenario clock starts when all are ready."
	}
	if m.err != nil {
		lines = append(lines, m.styles.bad.Render("FAILED: "+clean(m.err.Error())))
	}
	upcoming := m.upcoming()
	if len(upcoming) == 0 {
		label := "No upcoming scheduled events."
		if m.done {
			label = "Run finished. Press q for the summary."
		}
		lines = append(lines, m.styles.muted.Render(label))
	}
	for i, event := range upcoming {
		if len(lines) >= max(1, height/2) {
			break
		}
		line := clock(math.Ceil((event.At - m.elapsed()).Seconds())) + "  " + eventLabel(event)
		if i == 0 {
			line = m.styles.warn.Render(line)
		}
		lines = append(lines, fit(line, width))
	}
	if height-len(lines) >= 2 {
		lines = append(lines, m.styles.muted.Render("Recent activity"))
		remaining := height - len(lines)
		for i := len(m.activity) - 1; i >= max(0, len(m.activity)-remaining); i-- {
			u := m.activity[i]
			elapsed := max(0, u.Snapshot.CapturedAt.Sub(m.startedAt).Seconds())
			label := clean(u.Snapshot.Name) + " " + string(u.Kind)
			if u.Kind == engine.UpdateFailed {
				label += ": " + clean(u.Snapshot.LastError)
			}
			lines = append(lines, m.styles.muted.Render(clock(elapsed)+"  "+label))
		}
	}
	return strings.Join(lines, "\n")
}

func (m *model) detailsBody() string {
	if len(m.streams) == 0 {
		return "No stream selected."
	}
	s := m.streams[m.selected]
	p := s.snapshot
	return fmt.Sprintf("%s\n%s > %s\n\nStatus          %s\nTarget          %s payloads/s\nGenerated       %d\nSent            %d\nIntentional loss %d (configured %.2f%%)\nDelay           %s\nBytes sent      %d\nSeed            %d\n\n%s\n\nenter / esc: back",
		clean(s.config.Name), strings.ToUpper(string(s.config.Protocol)), clean(s.config.Target), p.Status,
		compact(float64(p.TargetRate)), p.PacketsGenerated, p.PacketsSent, p.PacketsDropped, p.LossPercent,
		delayLabel(p), p.BytesSent, s.config.Seed, m.styles.bad.Render(clean(p.LastError)))
}

func (m *model) helpBody() string {
	return `up/down or j/k   Select a stream
p                Pause/resume selected stream
e                Edit selected stream's target rate
enter            Toggle stream details
v                Switch topology / metrics view
a                Toggle packet animation
?                Toggle help
esc              Return to dashboard
q or Ctrl-C      Stop all streams and print a summary
Ctrl-Z           Suspend process (Unix); resume with fg

Rates are payloads/s over measured snapshot intervals.
Drops are intentional simulation, not measured network loss.
TCP sends are application writes, not TCP segments.
Moving dots illustrate sampled sends, not individual packets or arrivals.
UDP paths show a local socket and target, not a receiver handshake.
Paused streams animate only while measured delayed sends are draining.
The chart shows measured sending over the last 60 seconds.
The timeline shows the configured schedule, not delivery timing.
Scenario time keeps advancing while the process is suspended.
An end time appears only when every stream has a scheduled stop.
Completed runs remain visible until you press q.

Omit --tui for plain console output.
NO_COLOR=1 disables colors. TRAFFICCONTROL_ASCII=1 uses ASCII.
Rate editor: type digits, Enter applies, Esc cancels, Ctrl-U clears.
Changes take effect only after the engine confirms them.
Controls change this run only. Later YAML events still apply.`
}

func (m *model) scrollModal(delta int) {
	limit := max(0, len(m.modalLines())-max(1, m.height-8))
	m.scroll = min(limit, max(0, m.scroll+delta))
}

func (m *model) modalLines() []string {
	body := m.helpBody()
	if m.details {
		body = m.detailsBody()
	}
	if m.editor != nil {
		body = m.rateEditorBody()
	}
	return strings.Split(ansi.Wrap(body, max(1, m.width-6), ""), "\n")
}

func (m *model) progress(width int, fraction float64) string {
	filled := min(width, max(0, int(float64(width)*fraction)))
	on, off := "=", "-"
	if !m.ascii {
		on, off = "\u2501", "\u2500"
	}
	return m.styles.accent.Render(strings.Repeat(on, filled)) + m.styles.border.Render(strings.Repeat(off, max(0, width-filled)))
}

func (m *model) box(title, body string, width, height int) string {
	inner := max(0, width-2)
	tl, tr, bl, br, horizontal, vertical := "+", "+", "+", "+", "-", "|"
	if !m.ascii {
		tl, tr, bl, br, horizontal, vertical = "\u256d", "\u256e", "\u2570", "\u256f", "\u2500", "\u2502"
	}
	label := ansi.Truncate(" "+clean(title)+" ", max(0, inner-1), "~")
	top := m.styles.border.Render(tl+horizontal) + m.styles.accent.Render(label) + m.styles.border.Render(strings.Repeat(horizontal, max(0, inner-1-ansi.StringWidth(label)))+tr)
	lines := []string{top}
	content := strings.Split(body, "\n")
	for i := 0; i < height-2; i++ {
		line := ""
		if i < len(content) {
			line = content[i]
		}
		lines = append(lines, m.styles.border.Render(vertical)+" "+fit(line, max(0, width-4))+" "+m.styles.border.Render(vertical))
	}
	lines = append(lines, m.styles.border.Render(bl+strings.Repeat(horizontal, inner)+br))
	return strings.Join(lines, "\n")
}
