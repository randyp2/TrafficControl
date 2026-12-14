package tui

import (
	"errors"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/randyp2/trafficcontrol/internal/engine"
	"github.com/randyp2/trafficcontrol/internal/scenario"
)

func controlledModel() *model {
	m := dashboardModel()
	m.controller = engine.NewController()
	m.width, m.height = 80, 24
	return m
}

func TestPauseWaitsForEngineConfirmation(t *testing.T) {
	m := controlledModel()
	_, cmd := m.Update(tea.KeyPressMsg{Code: 'p'})
	if cmd == nil || m.pending == nil || m.pending.Action != scenario.ActionPause {
		t.Fatal("pause did not create an asynchronous command")
	}
	if m.streams[0].snapshot.Status != engine.StreamStatusRunning {
		t.Fatal("dashboard showed paused before the engine confirmed it")
	}
	snapshot := m.streams[0].snapshot
	snapshot.Status = engine.StreamStatusPaused
	snapshot.CapturedAt = snapshot.CapturedAt.Add(time.Millisecond)
	m.Update(controlResultMsg{event: *m.pending, snapshot: snapshot})
	if m.pending != nil || m.streams[0].snapshot.Status != engine.StreamStatusPaused {
		t.Fatal("confirmed pause was not reflected")
	}
	m.Update(tea.KeyPressMsg{Code: 'p'})
	if m.pending == nil || m.pending.Action != scenario.ActionResume {
		t.Fatal("p did not request resume for a paused stream")
	}
}

func TestRateEditorValidatesAndWaitsForConfirmation(t *testing.T) {
	m := controlledModel()
	m.Update(tea.KeyPressMsg{Code: 'e'})
	if m.editor == nil || m.editor.value != "100000" {
		t.Fatal("editor did not prefill the current target")
	}
	m.Update(tea.PasteMsg{Content: "0"})
	_, cmd := m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd != nil || m.pending != nil || m.editor.err == "" {
		t.Fatal("invalid input reached the engine")
	}
	m.Update(tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl})
	m.Update(tea.PasteMsg{Content: "2000"})
	_, cmd = m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if cmd == nil || m.pending == nil || m.streams[0].snapshot.TargetRate != 100000 {
		t.Fatal("rate edit was not pending without optimistic state changes")
	}
	snapshot := m.streams[0].snapshot
	snapshot.TargetRate = 2000
	snapshot.CapturedAt = snapshot.CapturedAt.Add(time.Millisecond)
	m.Update(controlResultMsg{event: *m.pending, snapshot: snapshot})
	if m.editor != nil || m.pending != nil || m.streams[0].snapshot.TargetRate != 2000 {
		t.Fatal("confirmed rate did not close the editor and update the stream")
	}
	if m.scenario.Streams[0].Rate != 100000 {
		t.Fatal("runtime edit modified the scenario configuration")
	}
}

func TestRateEditorCapturesInputAndRejectsMultilinePaste(t *testing.T) {
	m := controlledModel()
	m.Update(tea.KeyPressMsg{Code: 'e'})
	m.Update(tea.KeyPressMsg{Code: 'q', Text: "q"})
	m.Update(tea.KeyPressMsg{Code: 'v', Text: "v"})
	if m.stopping || m.metrics || m.editor.err == "" {
		t.Fatal("typing in the editor triggered dashboard shortcuts")
	}
	m.Update(tea.PasteMsg{Content: "2000\nq"})
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	if m.pending != nil || m.editor.value != "100000" {
		t.Fatal("multiline paste submitted or altered the field")
	}
	m.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	if m.editor != nil || m.pending != nil {
		t.Fatal("escape did not cancel the edit")
	}
}

func TestRejectedControlKeepsStateAndEditor(t *testing.T) {
	m := controlledModel()
	m.Update(tea.KeyPressMsg{Code: 'e'})
	m.Update(tea.PasteMsg{Content: "2000"})
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	m.Update(controlResultMsg{event: *m.pending, err: errors.New("stream has stopped")})
	if m.pending != nil || m.editor == nil || m.editor.err == "" || m.streams[0].snapshot.TargetRate != 100000 {
		t.Fatal("rejection was not shown without changing state")
	}
}

func TestStaleAcknowledgmentDoesNotOverwriteNewerScheduledState(t *testing.T) {
	m := controlledModel()
	m.Update(tea.KeyPressMsg{Code: 'e'})
	m.Update(tea.PasteMsg{Content: "2000"})
	m.Update(tea.KeyPressMsg{Code: tea.KeyEnter})
	manual := m.streams[0].snapshot
	manual.TargetRate, manual.CapturedAt = 2000, manual.CapturedAt.Add(time.Millisecond)
	scheduled := manual
	scheduled.TargetRate, scheduled.CapturedAt = 3000, manual.CapturedAt.Add(time.Millisecond)
	m.apply(engine.StreamUpdate{Kind: engine.UpdateRateChanged, Snapshot: scheduled})
	m.Update(controlResultMsg{event: *m.pending, snapshot: manual})
	if m.streams[0].snapshot.TargetRate != 3000 {
		t.Fatal("late confirmation overwrote a newer scheduled change")
	}
}

func TestControlsRejectStoppedStreamAndEditorFitsMinimum(t *testing.T) {
	m := controlledModel()
	m.streams[0].snapshot.Status = engine.StreamStatusStopped
	m.Update(tea.KeyPressMsg{Code: 'e'})
	if m.editor != nil || !m.noticeError {
		t.Fatal("stopped stream accepted an edit")
	}
	m.streams[0].snapshot.Status = engine.StreamStatusRunning
	m.Update(tea.KeyPressMsg{Code: 'e'})
	m.width, m.height = 48, 16
	m.editor.err = "Enter a whole number from 1 to 1000000000."
	frame := m.View().Content
	for _, want := range []string{"Edit target rate", "Target rate:", "whole number", "esc cancel"} {
		if !strings.Contains(frame, want) {
			t.Errorf("minimum editor missing %q:\n%s", want, frame)
		}
	}
}
