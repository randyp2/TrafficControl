package tui

import (
	"fmt"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/randyp2/trafficcontrol/internal/engine"
	"github.com/randyp2/trafficcontrol/internal/scenario"
)

type rateEditor struct {
	stream  string
	value   string
	replace bool
	err     string
}

type controlResultMsg struct {
	event    scenario.Event
	snapshot engine.StreamSnapshot
	err      error
}

func (m *model) canControl() bool {
	m.noticeError = true
	switch {
	case m.pending != nil:
		m.notice = "Waiting for the engine to confirm the pending change."
	case m.done || m.stopping:
		m.notice = "This run has finished or is stopping."
	case len(m.streams) == 0 || m.startedAt.IsZero():
		m.notice = "Wait for streams to finish connecting."
	case m.controller == nil:
		m.notice = "Runtime controls are unavailable."
	default:
		s := m.streams[m.selected].snapshot
		if s.Status == engine.StreamStatusRunning || s.Status == engine.StreamStatusPaused {
			m.notice, m.noticeError = "", false
			return true
		}
		m.notice = "Select a running or paused stream."
	}
	return false
}

func (m *model) submitControl(event scenario.Event) tea.Cmd {
	m.pending = &event
	m.notice, m.noticeError = "Applying "+string(event.Action)+" to "+clean(event.Stream)+"...", false
	controller, ctx := m.controller, m.ctx
	return func() tea.Msg {
		snapshot, err := controller.Apply(ctx, event)
		return controlResultMsg{event: event, snapshot: snapshot, err: err}
	}
}

func (m *model) controlFinished(result controlResultMsg) {
	if m.pending == nil || result.event != *m.pending {
		return
	}
	m.pending = nil
	if result.err != nil {
		m.notice, m.noticeError = "Change not confirmed: "+clean(strings.TrimSpace(result.err.Error())), true
		if m.editor != nil {
			m.editor.err = m.notice
		}
		return
	}
	kind := engine.UpdateRateChanged
	if result.event.Action == scenario.ActionPause {
		kind = engine.UpdatePaused
	} else if result.event.Action == scenario.ActionResume {
		kind = engine.UpdateResumed
	}
	m.apply(engine.StreamUpdate{Kind: kind, Snapshot: result.snapshot})
	m.notice, m.noticeError = "Applied: "+eventLabel(result.event), false
	m.editor = nil
}

func (m *model) openRateEditor() {
	s := m.streams[m.selected].snapshot
	m.editor = &rateEditor{stream: s.Name, value: strconv.Itoa(s.TargetRate), replace: true}
}

func (m *model) editRate(key tea.KeyPressMsg) tea.Cmd {
	if m.pending != nil {
		return nil
	}
	switch key.String() {
	case "esc":
		m.editor = nil
	case "enter":
		if m.editor.err != "" {
			return nil
		}
		rate, err := strconv.Atoi(m.editor.value)
		if err != nil || rate < 1 || rate > 1_000_000_000 {
			m.editor.err = "Enter a whole number from 1 to 1000000000."
			return nil
		}
		return m.submitControl(scenario.Event{Stream: m.editor.stream, Action: scenario.ActionSetRate, Rate: rate})
	case "ctrl+u":
		m.editor.value, m.editor.err, m.editor.replace = "", "", false
	case "backspace", "ctrl+h":
		if m.editor.replace {
			m.editor.value = ""
		} else if len(m.editor.value) > 0 {
			m.editor.value = m.editor.value[:len(m.editor.value)-1]
		}
		m.editor.replace, m.editor.err = false, ""
	default:
		if key.Text != "" {
			m.appendRateText(key.Text)
		} else if key.Code >= '0' && key.Code <= '9' {
			m.appendRateText(string(key.Code))
		}
	}
	return nil
}

func (m *model) appendRateText(text string) {
	if strings.IndexFunc(text, func(r rune) bool { return r < '0' || r > '9' }) >= 0 {
		m.editor.err = "Use digits on one line; nothing was applied."
		return
	}
	value := m.editor.value
	if m.editor.replace {
		value = ""
	}
	if len(value)+len(text) > 10 {
		m.editor.err = "Rate must be at most 1000000000."
		return
	}
	m.editor.value, m.editor.replace, m.editor.err = value+text, false, ""
}

func (m *model) rateEditorBody() string {
	message := "Whole-number payloads/s. Type to replace; Ctrl-U clears."
	if m.editor.err != "" {
		message = m.styles.bad.Render(m.editor.err)
	} else if m.pending != nil {
		message = m.styles.warn.Render("Applying... waiting for engine confirmation.")
	}
	return fmt.Sprintf("%s\n\nTarget rate: %s_\n\n%s\n\nCurrent run only. Later scheduled events still apply.",
		clean(m.editor.stream), m.editor.value, message)
}
