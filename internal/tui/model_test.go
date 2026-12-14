package tui

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/randyp2/trafficcontrol/internal/engine"
	"github.com/randyp2/trafficcontrol/internal/scenario"
)

func dashboardModel() *model {
	s := scenario.Scenario{
		Name: "staging-soak",
		Streams: []scenario.Stream{
			{Name: "telemetry", Protocol: scenario.ProtocolUDP, Target: "127.0.0.1:5000", Rate: 100000},
			{Name: "backend", Protocol: scenario.ProtocolTCP, Target: "127.0.0.1:6000", Rate: 50000},
			{Name: "canary", Protocol: scenario.ProtocolUDP, Target: "127.0.0.1:5000", Rate: 10000},
		},
		Events: []scenario.Event{
			{At: 50 * time.Second, Stream: "canary", Action: scenario.ActionPause},
			{At: 60 * time.Second, Stream: "backend", Action: scenario.ActionSetRate, Rate: 75000},
			{At: 90 * time.Second, Stream: "telemetry", Action: scenario.ActionStop},
			{At: 90 * time.Second, Stream: "backend", Action: scenario.ActionStop},
			{At: 90 * time.Second, Stream: "canary", Action: scenario.ActionStop},
		},
	}
	m := newModel(s, newReporter(), func() {}, nil, false, true)
	start := time.Unix(1000, 0)
	m.now = start.Add(40 * time.Second)
	for _, stream := range s.Streams {
		for second := 0; second <= 40; second++ {
			kind := engine.UpdateSnapshot
			if second == 0 {
				kind = engine.UpdateStarted
			}
			generated := uint64(stream.Rate * second)
			dropped := uint64(0)
			if stream.Name == "telemetry" {
				dropped = generated / 20
			}
			m.apply(engine.StreamUpdate{Kind: kind, Snapshot: engine.StreamSnapshot{
				Name: stream.Name, Status: engine.StreamStatusRunning, TargetRate: stream.Rate,
				StartedAt: start, CapturedAt: start.Add(time.Duration(second) * time.Second),
				PacketsGenerated: generated, PacketsSent: generated - dropped,
				PacketsDropped: dropped, BytesSent: (generated - dropped) * 9,
			}})
		}
	}
	m.streams[0].snapshot.LossPercent = 5
	m.streams[0].snapshot.Latency = 40 * time.Millisecond
	m.streams[0].snapshot.Jitter = 8 * time.Millisecond
	return m
}

func TestRatesPreserveBaselineAcrossSettingChanges(t *testing.T) {
	m := dashboardModel()
	s := m.streams[0].snapshot
	s.CapturedAt = s.CapturedAt.Add(500 * time.Millisecond)
	s.PacketsGenerated += 50000
	s.PacketsSent += 45000
	s.PacketsDropped += 5000
	s.LossPercent = 10
	m.apply(engine.StreamUpdate{Kind: engine.UpdateLossChanged, Snapshot: s})
	s.CapturedAt = s.CapturedAt.Add(500 * time.Millisecond)
	s.PacketsGenerated += 50000
	s.PacketsSent += 45000
	s.PacketsDropped += 5000
	m.apply(engine.StreamUpdate{Kind: engine.UpdateSnapshot, Snapshot: s})
	stream := m.streams[0]
	if stream.generated != 100000 || stream.sent != 90000 || stream.dropped != 10000 {
		t.Fatalf("rates: generated=%v sent=%v dropped=%v", stream.generated, stream.sent, stream.dropped)
	}
	s.Status = engine.StreamStatusStopped
	m.apply(engine.StreamUpdate{Kind: engine.UpdateStopped, Snapshot: s})
	if m.streams[0].sent != 0 {
		t.Fatal("stopped stream still contributes a live send rate")
	}
}

func TestDashboardScheduleAndHistory(t *testing.T) {
	m := dashboardModel()
	if m.end != 90*time.Second || m.upcoming()[0].Action != scenario.ActionPause {
		t.Fatal("incorrect end time or event ordering")
	}
	partial := m.scenario
	partial.Events = partial.Events[:1]
	if newModel(partial, newReporter(), func() {}, nil, false, true).end != 0 {
		t.Fatal("invented an end time for streams without scheduled stops")
	}
	s := m.streams[0].snapshot
	for second := 41; second < 180; second++ {
		s.CapturedAt = s.StartedAt.Add(time.Duration(second) * time.Second)
		s.PacketsGenerated += 100000
		s.PacketsSent += 95000
		m.apply(engine.StreamUpdate{Kind: engine.UpdateSnapshot, Snapshot: s})
	}
	history := m.streams[0].history
	if len(history) > 61 || history[0].at.Before(s.CapturedAt.Add(-60*time.Second)) {
		t.Fatalf("history is not bounded to the last minute: %d entries", len(history))
	}
	m.Update(runResult{at: m.now})
	if len(m.upcoming()) != 0 {
		t.Fatal("completed run still shows future events as upcoming")
	}
	now := m.now
	m.Update(tickMsg(now.Add(time.Second)))
	if !m.now.Equal(now) {
		t.Fatal("completed run clock kept advancing")
	}
}

func TestKeyboardNavigationAndShutdown(t *testing.T) {
	m := dashboardModel()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m.cancel = cancel
	m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	if m.selected != 1 {
		t.Fatal("down did not select the next stream")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if !m.details {
		t.Fatal("enter did not open details")
	}
	m.Update(tea.KeyPressMsg{Code: '?'})
	if !m.help || m.details {
		t.Fatal("help did not replace details")
	}
	m.Update(tea.KeyPressMsg{Code: 'q'})
	if ctx.Err() == nil || !m.stopping {
		t.Fatal("quit did not cancel traffic")
	}
	_, cmd := m.Update(runResult{at: m.now})
	if cmd == nil {
		t.Fatal("dashboard did not exit after worker shutdown")
	}
}

func TestDashboardFitsTerminalAndSanitizesContent(t *testing.T) {
	for _, size := range [][2]int{{160, 46}, {118, 32}, {100, 30}, {80, 24}, {60, 20}, {48, 16}, {30, 8}} {
		for _, mode := range []string{"dashboard", "metrics", "details", "help", "editor"} {
			t.Run(fmt.Sprintf("%dx%d/%s", size[0], size[1], mode), func(t *testing.T) {
				m := dashboardModel()
				m.width, m.height = size[0], size[1]
				m.scenario.Name = "\x1b[2J東京 e\u0301 🚀\nscenario"
				m.streams[0].config.Name = "\x1b[31m東京 e\u0301 🚀\nstream"
				m.details, m.help = mode == "details", mode == "help"
				m.metrics = mode == "metrics"
				if mode == "editor" {
					m.editor = &rateEditor{stream: m.streams[0].snapshot.Name, value: "10000"}
				}
				view := m.View()
				if !view.AltScreen {
					t.Fatal("dashboard did not request the alternate screen")
				}
				lines := strings.Split(view.Content, "\n")
				if len(lines) != m.height {
					t.Fatalf("rendered %d rows, want %d", len(lines), m.height)
				}
				for i, line := range lines {
					if width := ansi.StringWidth(line); width > m.width {
						t.Errorf("row %d has width %d, maximum %d", i, width, m.width)
					}
				}
				if strings.Contains(view.Content, "\x1b") {
					t.Fatal("monochrome rendering contains ANSI styling or injected escapes")
				}
				if m.width >= 48 && mode == "dashboard" && !strings.Contains(view.Content, "Streams") {
					t.Fatal("stream list disappeared in a supported terminal size")
				}
			})
		}
	}
}

func TestLargeStreamListKeepsSelectionVisible(t *testing.T) {
	m := dashboardModel()
	for i := 0; i < 1000; i++ {
		s := m.streams[0]
		s.config.Name = fmt.Sprintf("stream-%04d", i)
		m.streams = append(m.streams, s)
	}
	m.selected = len(m.streams) - 1
	if table := m.streamTable(70, 8); !strings.Contains(table, "stream-0999") || len(strings.Split(table, "\n")) > 8 {
		t.Fatalf("selection not visible in bounded table: %q", table)
	}
}

func TestDetailsCanScrollAtMinimumSize(t *testing.T) {
	m := dashboardModel()
	m.width, m.height, m.details = 48, 16, true
	for range 30 {
		m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	}
	if m.selected != 0 || !strings.Contains(m.View().Content, "Seed") {
		t.Fatal("detail scrolling failed to reveal fields below the small viewport")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	if m.details || m.scroll != 0 {
		t.Fatal("escape did not restore the dashboard")
	}
}
