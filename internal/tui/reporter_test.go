package tui

import (
	"fmt"
	"sync"
	"testing"

	"github.com/randyp2/trafficcontrol/internal/engine"
)

func TestReporterCoalescesConcurrentUpdatesAndBoundsActivity(t *testing.T) {
	r := newReporter()
	var workers sync.WaitGroup
	for i := 0; i < 4; i++ {
		workers.Add(1)
		go func(i int) {
			defer workers.Done()
			for n := 0; n < 1000; n++ {
				r.Report(engine.StreamUpdate{Kind: engine.UpdateLossChanged, Snapshot: engine.StreamSnapshot{
					Name: fmt.Sprintf("stream-%d", i), PacketsSent: uint64(n),
				}})
			}
		}(i)
	}
	workers.Wait()
	updates, events := r.drain()
	if len(updates) != 4 || len(events) != eventLimit {
		t.Fatalf("updates=%d events=%d", len(updates), len(events))
	}
	for _, update := range updates {
		if update.Snapshot.PacketsSent != 999 {
			t.Fatal("lost the most recent stream counters")
		}
	}
	updates, events = r.drain()
	if len(updates) != 0 || len(events) != 0 {
		t.Fatal("drain returned previously consumed updates")
	}
}
