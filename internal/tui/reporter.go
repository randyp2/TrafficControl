package tui

import (
	"sort"
	"sync"

	"github.com/randyp2/trafficcontrol/internal/engine"
)

const eventLimit = 64

// reporter coalesces snapshots so senders never wait for terminal rendering.
// Lifecycle messages are retained separately as a bounded activity log.
type reporter struct {
	mu     sync.Mutex
	latest map[string]engine.StreamUpdate
	events []engine.StreamUpdate
}

var _ engine.Reporter = (*reporter)(nil)

func newReporter() *reporter {
	return &reporter{latest: make(map[string]engine.StreamUpdate)}
}

func (r *reporter) Report(update engine.StreamUpdate) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.latest[update.Snapshot.Name] = update
	if update.Kind != engine.UpdateSnapshot {
		if len(r.events) == eventLimit {
			copy(r.events, r.events[1:])
			r.events = r.events[:eventLimit-1]
		}
		r.events = append(r.events, update)
	}
}

func (r *reporter) drain() ([]engine.StreamUpdate, []engine.StreamUpdate) {
	r.mu.Lock()
	defer r.mu.Unlock()
	updates := make([]engine.StreamUpdate, 0, len(r.latest))
	for name, update := range r.latest {
		updates = append(updates, update)
		delete(r.latest, name)
	}
	sort.Slice(updates, func(i, j int) bool {
		return updates[i].Snapshot.Name < updates[j].Snapshot.Name
	})
	events := r.events
	r.events = nil
	sort.SliceStable(events, func(i, j int) bool {
		return events[i].Snapshot.CapturedAt.Before(events[j].Snapshot.CapturedAt)
	})
	return updates, events
}
