package tui

import (
	"bytes"
	"context"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/randyp2/trafficcontrol/internal/scenario"
)

func TestDashboardRunStopsTrafficAndSummarizes(t *testing.T) {
	for _, scheduledStop := range []bool{false, true} {
		name := "quit"
		if scheduledStop {
			name = "scheduled-stop"
		}
		t.Run(name, func(t *testing.T) {
			listener, err := net.ListenPacket("udp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer listener.Close()
			s := scenario.Scenario{Name: "dashboard-test", Streams: []scenario.Stream{{
				Name: "telemetry", Protocol: scenario.ProtocolUDP, Target: listener.LocalAddr().String(), Rate: 1000, Payload: "test",
			}}}
			if scheduledStop {
				s.Events = []scenario.Event{{At: 50 * time.Millisecond, Stream: "telemetry", Action: scenario.ActionStop}}
			}
			input, writer := io.Pipe()
			defer input.Close()
			defer writer.Close()
			go func() {
				time.Sleep(200 * time.Millisecond)
				_, _ = io.WriteString(writer, "q")
			}()
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			var output bytes.Buffer
			if err := run(ctx, s, input, &output, tea.WithoutRenderer(), tea.WithoutSignalHandler(), tea.WithContext(ctx)); err != nil {
				t.Fatal(err)
			}
			for _, want := range []string{"TrafficControl summary:", "telemetry: status=stopped", "intentional_drops=0"} {
				if !strings.Contains(output.String(), want) {
					t.Errorf("missing %q in summary: %s", want, output.String())
				}
			}
			if err := listener.SetReadDeadline(time.Now().Add(time.Second)); err != nil {
				t.Fatal(err)
			}
			if _, _, err := listener.ReadFrom(make([]byte, 100)); err != nil {
				t.Fatalf("no actual traffic reached the receiver: %v", err)
			}
		})
	}
}

func TestASCIIOverride(t *testing.T) {
	t.Setenv("TRAFFICCONTROL_ASCII", "1")
	if !asciiTerminal() {
		t.Fatal("ASCII override ignored")
	}
	t.Setenv("TRAFFICCONTROL_ASCII", "")
	t.Setenv("LC_ALL", "C")
	if !asciiTerminal() {
		t.Fatal("C locale should use ASCII")
	}
	t.Setenv("LC_ALL", "en_US.UTF-8")
	if asciiTerminal() {
		t.Fatal("UTF-8 locale should support Unicode")
	}
}
