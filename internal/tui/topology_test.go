package tui

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/randyp2/trafficcontrol/internal/engine"
)

func TestTopologyConnectsStreamsToConfiguredTargets(t *testing.T) {
	m := dashboardModel()
	m.ascii = false
	frame := m.topology(138, 15)
	for _, want := range []string{"LOCAL ENGINE", "> telemetry", "backend", "canary", "UDP target", "TCP target", "127.0.0.1:5000", "127.0.0.1:6000", "→", "●", "not delivery"} {
		if !strings.Contains(frame, want) {
			t.Errorf("topology missing %q:\n%s", want, frame)
		}
	}
	before := frame
	m.now = m.now.Add(500 * time.Millisecond)
	if after := m.topology(138, 15); after == before {
		t.Fatal("packet markers did not move between animation frames")
	}
	for _, line := range strings.Split(frame, "\n") {
		if ansi.StringWidth(line) != 138 {
			t.Fatalf("topology row width=%d, want 138", ansi.StringWidth(line))
		}
	}
}

func TestPacketAnimationReflectsMeasuredActivity(t *testing.T) {
	tests := []struct {
		name   string
		change func(*model)
		active bool
	}{
		{name: "running", active: true, change: func(m *model) {}},
		{name: "no sends", change: func(m *model) { m.streams[0].sent = 0 }},
		{name: "no successful sends", change: func(m *model) { m.streams[0].sample.PacketsSent = 0 }},
		{name: "stopped", change: func(m *model) { m.streams[0].snapshot.Status = engine.StreamStatusStopped }},
		{name: "failed", change: func(m *model) { m.streams[0].snapshot.Status = engine.StreamStatusFailed }},
		{name: "paused with old running sample", change: func(m *model) { m.streams[0].snapshot.Status = engine.StreamStatusPaused }},
		{name: "paused and draining", active: true, change: func(m *model) {
			m.streams[0].snapshot.Status = engine.StreamStatusPaused
			m.streams[0].sample.Status = engine.StreamStatusPaused
		}},
		{name: "paused with no post-pause sends", change: func(m *model) {
			m.streams[0].snapshot.Status = engine.StreamStatusPaused
			m.streams[0].sample.Status = engine.StreamStatusPaused
			m.streams[0].pauseSent = m.streams[0].sample.PacketsSent
		}},
		{name: "stale sample", change: func(m *model) { m.now = m.now.Add(3 * time.Second) }},
		{name: "motion disabled", change: func(m *model) { m.motionOff = true }},
		{name: "run finished", change: func(m *model) { m.done = true }},
		{name: "stopping", change: func(m *model) { m.stopping = true }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := dashboardModel()
			tt.change(m)
			position, active := m.packetPosition(m.streams[0], 0, 30)
			if active != tt.active || position < 0 || position >= 30 {
				t.Fatalf("position=%d active=%t, want active=%t", position, active, tt.active)
			}
		})
	}
}

func TestCoalescedPauseRetainsAnimationBaseline(t *testing.T) {
	m := dashboardModel()
	s := m.streams[0].snapshot
	s.Status = engine.StreamStatusPaused
	s.CapturedAt = s.CapturedAt.Add(100 * time.Millisecond)
	m.reporter.Report(engine.StreamUpdate{Kind: engine.UpdatePaused, Snapshot: s})
	s.PacketsSent += 20
	s.CapturedAt = s.CapturedAt.Add(900 * time.Millisecond)
	m.reporter.Report(engine.StreamUpdate{Kind: engine.UpdateSnapshot, Snapshot: s})
	m.now = s.CapturedAt
	m.collect()
	if m.streams[0].pauseSent != s.PacketsSent-20 {
		t.Fatal("coalesced snapshot lost the exact pause baseline")
	}
	if _, active := m.packetPosition(m.streams[0], 0, 30); !active {
		t.Fatal("measured sends after pause were not shown as draining")
	}
}

func TestTopologyControlsAndCompactSelection(t *testing.T) {
	m := dashboardModel()
	m.width, m.height = 60, 20
	if m.metrics {
		t.Fatal("topology is not the default view")
	}
	m.Update(tea.KeyPressMsg{Code: 'v'})
	if !m.metrics {
		t.Fatal("v did not switch to metrics")
	}
	m.Update(tea.KeyPressMsg{Code: 'v'})
	m.Update(tea.KeyPressMsg{Code: 'a'})
	if m.metrics || !m.motionOff {
		t.Fatal("view or animation toggle failed")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	m.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	frame := m.View().Content
	if !strings.Contains(frame, "> canary") || !strings.Contains(frame, "127.0.0.1:5000") || !strings.Contains(frame, "not delivery") {
		t.Fatalf("compact topology lost selected stream or endpoint:\n%s", frame)
	}
	m.help = true
	m.Update(tea.KeyPressMsg{Code: 'v'})
	if m.metrics {
		t.Fatal("view switched behind an open help screen")
	}
}
