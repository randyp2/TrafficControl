package tui

import (
	"context"
	"sort"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/randyp2/trafficcontrol/internal/engine"
	"github.com/randyp2/trafficcontrol/internal/scenario"
)

type ratePoint struct {
	at   time.Time
	sent float64
}

type streamView struct {
	config                   scenario.Stream
	snapshot                 engine.StreamSnapshot
	sample                   engine.StreamSnapshot
	generated, sent, dropped float64
	pauseSent                uint64
	history                  []ratePoint
}

type tickMsg time.Time

type runResult struct {
	err      error
	at       time.Time
	canceled bool
}

type model struct {
	scenario       scenario.Scenario
	streams        []streamView
	indices        map[string]int
	events         []scenario.Event
	activity       []engine.StreamUpdate
	reporter       *reporter
	controller     *engine.Controller
	ctx            context.Context
	finished       <-chan runResult
	cancel         context.CancelFunc
	width, height  int
	selected       int
	scroll         int
	startedAt, now time.Time
	end            time.Duration
	done, stopping bool
	details, help  bool
	metrics        bool
	motionOff      bool
	editor         *rateEditor
	pending        *scenario.Event
	notice         string
	noticeError    bool
	err            error
	styles         theme
	ascii          bool
}

func newModel(s scenario.Scenario, r *reporter, cancel context.CancelFunc, finished <-chan runResult, color, ascii bool) *model {
	m := &model{
		scenario: s, reporter: r, cancel: cancel, finished: finished,
		ctx:     context.Background(),
		indices: make(map[string]int), now: time.Now(), styles: newTheme(color), ascii: ascii,
		events: append([]scenario.Event(nil), s.Events...),
	}
	for i, stream := range s.Streams {
		m.indices[stream.Name] = i
		m.streams = append(m.streams, streamView{
			config:   stream,
			snapshot: engine.StreamSnapshot{Name: stream.Name, TargetRate: stream.Rate},
		})
	}
	sort.SliceStable(m.events, func(i, j int) bool { return m.events[i].At < m.events[j].At })
	// A last event is not an end time unless every stream has a scheduled stop.
	stops := make(map[string]time.Duration)
	for _, event := range m.events {
		if event.Action == scenario.ActionStop {
			if _, exists := stops[event.Stream]; !exists {
				stops[event.Stream] = event.At
			}
		}
	}
	if len(stops) == len(s.Streams) {
		for _, at := range stops {
			m.end = max(m.end, at)
		}
	}
	return m
}

func (m *model) Init() tea.Cmd {
	return tea.Batch(nextTick(), func() tea.Msg { return <-m.finished })
}

func nextTick() tea.Cmd {
	return tea.Tick(100*time.Millisecond, func(at time.Time) tea.Msg { return tickMsg(at) })
}

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
	case tickMsg:
		if m.done {
			return m, nil
		}
		m.now = time.Time(msg)
		m.collect()
		if !m.done {
			return m, nextTick()
		}
	case runResult:
		m.collect()
		m.now, m.err, m.done = msg.at, msg.err, true
		if m.pending != nil {
			m.notice, m.noticeError = "Run finished before the change was confirmed.", true
		}
		m.editor, m.pending = nil, nil
		for i := range m.streams {
			s := &m.streams[i]
			if s.snapshot.Status == "" {
				s.snapshot.Status = engine.StreamStatusStopped
				if msg.err != nil {
					s.snapshot.Status = engine.StreamStatusFailed
					s.snapshot.LastError = msg.err.Error()
				}
			}
		}
		if m.stopping || msg.canceled {
			return m, tea.Quit
		}
	case controlResultMsg:
		m.controlFinished(msg)
	case tea.PasteMsg:
		if m.editor != nil && m.pending == nil {
			m.appendRateText(msg.Content)
		}
	case tea.KeyPressMsg:
		if m.editor != nil && msg.String() != "ctrl+c" && msg.String() != "ctrl+z" {
			return m, m.editRate(msg)
		}
		switch msg.String() {
		case "q", "ctrl+c":
			if m.done {
				return m, tea.Quit
			}
			m.stopping = true
			m.cancel()
		case "ctrl+z":
			return m, tea.Suspend
		case "p":
			if !m.help && !m.details && m.canControl() {
				s := m.streams[m.selected].snapshot
				action := scenario.ActionPause
				if s.Status == engine.StreamStatusPaused {
					action = scenario.ActionResume
				}
				return m, m.submitControl(scenario.Event{Stream: s.Name, Action: action})
			}
		case "e":
			if !m.help && !m.details && m.canControl() {
				m.openRateEditor()
			}
		case "v":
			if !m.help && !m.details {
				m.metrics = !m.metrics
			}
		case "a":
			m.motionOff = !m.motionOff
		case "up", "k":
			if m.help || m.details {
				m.scrollModal(-1)
			} else {
				m.selected = max(0, m.selected-1)
			}
		case "down", "j":
			if m.help || m.details {
				m.scrollModal(1)
			} else {
				m.selected = min(max(0, len(m.streams)-1), m.selected+1)
			}
		case "enter":
			m.details = !m.details
			m.help = false
			m.scroll = 0
		case "?":
			m.help = !m.help
			m.details = false
			m.scroll = 0
		case "esc":
			m.help, m.details = false, false
			m.scroll = 0
		}
	}
	return m, nil
}

func (m *model) collect() {
	updates, events := m.reporter.drain()
	// Preserve the exact pause counter even when a later snapshot is coalesced.
	for _, event := range events {
		if index, exists := m.indices[event.Snapshot.Name]; exists && event.Kind == engine.UpdatePaused {
			m.streams[index].pauseSent = event.Snapshot.PacketsSent
		}
	}
	for _, update := range updates {
		m.apply(update)
	}
	m.activity = append(m.activity, events...)
	if len(m.activity) > eventLimit {
		m.activity = m.activity[len(m.activity)-eventLimit:]
	}
}

func (m *model) apply(update engine.StreamUpdate) {
	index, exists := m.indices[update.Snapshot.Name]
	if !exists {
		return
	}
	s := &m.streams[index]
	snapshot := update.Snapshot
	if !s.snapshot.CapturedAt.IsZero() && snapshot.CapturedAt.Before(s.snapshot.CapturedAt) {
		return
	}
	if update.Kind == engine.UpdatePaused {
		s.pauseSent = snapshot.PacketsSent
	}
	s.snapshot = snapshot
	if !snapshot.StartedAt.IsZero() && (m.startedAt.IsZero() || snapshot.StartedAt.Before(m.startedAt)) {
		m.startedAt = snapshot.StartedAt
	}
	if s.sample.CapturedAt.IsZero() {
		s.sample.CapturedAt = snapshot.StartedAt
	}
	// Settings changes do not reset interval-rate baselines.
	if update.Kind == engine.UpdateSnapshot || update.Kind == engine.UpdateStopped ||
		update.Kind == engine.UpdateCanceled || update.Kind == engine.UpdateFailed {
		elapsed := snapshot.CapturedAt.Sub(s.sample.CapturedAt).Seconds()
		if elapsed > 0 {
			s.generated = counterRate(snapshot.PacketsGenerated, s.sample.PacketsGenerated, elapsed)
			s.sent = counterRate(snapshot.PacketsSent, s.sample.PacketsSent, elapsed)
			s.dropped = counterRate(snapshot.PacketsDropped, s.sample.PacketsDropped, elapsed)
			s.history = append(s.history, ratePoint{at: snapshot.CapturedAt, sent: s.sent})
			cutoff := snapshot.CapturedAt.Add(-60 * time.Second)
			for len(s.history) > 0 && s.history[0].at.Before(cutoff) {
				s.history = s.history[1:]
			}
			if len(s.history) > 120 {
				s.history = s.history[len(s.history)-120:]
			}
		}
		s.sample = snapshot
	}
	if snapshot.Status == engine.StreamStatusStopped || snapshot.Status == engine.StreamStatusFailed {
		s.generated, s.sent, s.dropped = 0, 0, 0
	}
}

func counterRate(current, previous uint64, elapsed float64) float64 {
	if current < previous || elapsed <= 0 {
		return 0
	}
	return float64(current-previous) / elapsed
}

func (m *model) elapsed() time.Duration {
	if m.startedAt.IsZero() {
		return 0
	}
	return max(0, m.now.Sub(m.startedAt))
}

func (m *model) upcoming() []scenario.Event {
	if m.done || m.stopping || m.startedAt.IsZero() {
		return nil
	}
	var events []scenario.Event
	for _, event := range m.events {
		s := m.streams[m.indices[event.Stream]]
		if event.At > m.elapsed() && s.snapshot.Status != engine.StreamStatusStopped && s.snapshot.Status != engine.StreamStatusFailed {
			events = append(events, event)
		}
	}
	return events
}
