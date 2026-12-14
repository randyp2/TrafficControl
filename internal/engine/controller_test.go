package engine

import (
	"context"
	"errors"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/randyp2/trafficcontrol/internal/scenario"
)

func startControlledRun(t *testing.T, names []string, events []scenario.Event) (*Controller, *channelReporter, net.PacketConn) {
	t.Helper()
	listener, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	s := scenario.Scenario{Name: "controls", Events: events}
	for _, name := range names {
		s.Streams = append(s.Streams, scenario.Stream{
			Name: name, Protocol: scenario.ProtocolUDP, Target: listener.LocalAddr().String(), Rate: 1000, Payload: "test",
		})
	}
	controller := NewController()
	reporter := &channelReporter{updates: make(chan StreamUpdate, 32)}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- Run(ctx, s, reporter, nil, controller) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("controlled run failed: %v", err)
			}
		case <-time.After(time.Second):
			t.Error("controlled run did not shut down")
		}
	})
	for range names {
		waitForUpdate(t, reporter.updates, UpdateStarted)
	}
	return controller, reporter, listener
}

func applyControl(t *testing.T, controller *Controller, event scenario.Event) StreamSnapshot {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	snapshot, err := controller.Apply(ctx, event)
	if err != nil {
		t.Fatal(err)
	}
	return snapshot
}

func TestControllerPausesChangesRateAndResumesRealTraffic(t *testing.T) {
	c, _, listener := startControlledRun(t, []string{"telemetry"}, nil)
	paused := applyControl(t, c, scenario.Event{Stream: "telemetry", Action: scenario.ActionPause})
	if paused.Status != StreamStatusPaused {
		t.Fatal("pause was acknowledged before the stream paused")
	}
	changed := applyControl(t, c, scenario.Event{Stream: "telemetry", Action: scenario.ActionSetRate, Rate: 2000})
	if changed.Status != StreamStatusPaused || changed.TargetRate != 2000 {
		t.Fatalf("changing rate resumed or misconfigured the stream: %+v", changed)
	}
	time.Sleep(30 * time.Millisecond)
	noop := applyControl(t, c, scenario.Event{Stream: "telemetry", Action: scenario.ActionPause})
	if noop.PacketsGenerated != paused.PacketsGenerated {
		t.Fatal("generation continued while paused")
	}
	resumed := applyControl(t, c, scenario.Event{Stream: "telemetry", Action: scenario.ActionResume})
	if resumed.Status != StreamStatusRunning || resumed.TargetRate != 2000 {
		t.Fatal("resume did not preserve the edited rate")
	}
	if err := listener.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := listener.ReadFrom(make([]byte, 64)); err != nil {
		t.Fatalf("no real UDP traffic after resume: %v", err)
	}
	time.Sleep(20 * time.Millisecond)
	final := applyControl(t, c, scenario.Event{Stream: "telemetry", Action: scenario.ActionPause})
	if final.PacketsGenerated <= paused.PacketsGenerated {
		t.Fatal("resuming did not restart generation")
	}
}

func TestControllerRejectsInvalidCommandsWithoutStoppingTraffic(t *testing.T) {
	c, _, _ := startControlledRun(t, []string{"telemetry"}, nil)
	for _, event := range []scenario.Event{
		{Stream: "telemetry", Action: scenario.ActionSetRate, Rate: 0},
		{Stream: "telemetry", Action: scenario.ActionSetRate, Rate: -1},
		{Stream: "telemetry", Action: scenario.ActionSetRate, Rate: 1_000_000_001},
		{Stream: "telemetry", Action: scenario.ActionStop},
		{Stream: "missing", Action: scenario.ActionPause},
	} {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		_, err := c.Apply(ctx, event)
		cancel()
		if err == nil {
			t.Fatalf("accepted invalid command: %+v", event)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.Apply(ctx, scenario.Event{Stream: "telemetry", Action: scenario.ActionSetRate, Rate: 1234}); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled command returned %v", err)
	}
	paused := applyControl(t, c, scenario.Event{Stream: "telemetry", Action: scenario.ActionPause})
	if paused.TargetRate != 1000 {
		t.Fatal("rejected command changed the target rate")
	}
}

func TestScheduledRateOverridesEarlierManualRate(t *testing.T) {
	c, reporter, _ := startControlledRun(t, []string{"telemetry"}, []scenario.Event{
		{At: 150 * time.Millisecond, Stream: "telemetry", Action: scenario.ActionSetRate, Rate: 3000},
	})
	manual := applyControl(t, c, scenario.Event{Stream: "telemetry", Action: scenario.ActionSetRate, Rate: 2000})
	if manual.TargetRate != 2000 {
		t.Fatal("manual rate was not applied")
	}
	waitForUpdate(t, reporter.updates, UpdateRateChanged)
	scheduled := waitForUpdate(t, reporter.updates, UpdateRateChanged)
	if scheduled.Snapshot.TargetRate != 3000 {
		t.Fatal("later scheduled rate did not replace the manual setting")
	}
}

func TestControllerRejectsStoppedStreamWhileOthersRun(t *testing.T) {
	c, reporter, _ := startControlledRun(t, []string{"telemetry", "backend"}, []scenario.Event{
		{At: 50 * time.Millisecond, Stream: "telemetry", Action: scenario.ActionStop},
	})
	waitForUpdate(t, reporter.updates, UpdateStopped)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if _, err := c.Apply(ctx, scenario.Event{Stream: "telemetry", Action: scenario.ActionPause}); err == nil || !strings.Contains(err.Error(), "stopped") {
		t.Fatalf("stopped stream returned %v", err)
	}
	if snapshot := applyControl(t, c, scenario.Event{Stream: "backend", Action: scenario.ActionPause}); snapshot.Status != StreamStatusPaused {
		t.Fatal("stopped target blocked controls for another stream")
	}
}

func TestPendingCommandReturnsWhenStreamStops(t *testing.T) {
	streamCtx, cancel := context.WithCancel(context.Background())
	request := Command{ctx: context.Background(), event: scenario.Event{Stream: "blocked", Action: scenario.ActionPause}, reply: make(chan commandResult, 1)}
	go dispatchCommand(request, streamCtx, make(chan Command))
	cancel()
	select {
	case result := <-request.reply:
		if result.err == nil {
			t.Fatal("command to stopped stream reported success")
		}
	case <-time.After(time.Second):
		t.Fatal("pending command did not return after stream shutdown")
	}
}
