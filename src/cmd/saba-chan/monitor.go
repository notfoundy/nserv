package main

import "nserv/internal/nserv"

type EventKind int

const (
	EventStarting EventKind = iota
	EventReady
	EventStopped
	EventCrashed
	EventUnresponsive
	EventRecovered
	EventInterrupted // an operation on the game, see Snapshot.Interrupted
)

type Event struct {
	Kind EventKind
	Game string
}

// A game that crashes in a loop can look ready between two crashes, so recovery is only announced
// after this many good observations in a row.
const stableObservations = 4

type tracked struct {
	phase    nserv.Phase
	restarts int
	troubled bool
	stable   int
}

// Monitor turns successive snapshots into events worth announcing.
type Monitor struct {
	games       map[string]tracked
	interrupted *nserv.Operation
}

func (m *Monitor) Observe(snap nserv.Snapshot) []Event {
	// The states seen in the middle of an operation are meaningless; compare once it is over.
	if snap.Busy {
		return nil
	}
	first := m.games == nil
	next := make(map[string]tracked, len(snap.Games))
	var events, stopped []Event
	started := false

	for _, g := range snap.Games {
		prev, known := m.games[g.Name]
		cur := tracked{phase: g.Phase(), restarts: g.Restarts, troubled: prev.troubled}
		// The engine may have restarted a crashed game between two observations.
		if known && cur.phase != nserv.PhaseStopped && g.Restarts > prev.restarts {
			cur.phase = nserv.PhaseCrashed
		}
		if prev.phase == nserv.PhaseStopped && cur.phase != nserv.PhaseStopped {
			started = true
		}

		switch cur.phase {
		case nserv.PhaseStopped:
			if prev.phase != nserv.PhaseStopped {
				stopped = append(stopped, Event{EventStopped, g.Name})
			}
			cur.troubled = false
		case nserv.PhaseStarting:
			if prev.phase == nserv.PhaseStopped {
				events = append(events, Event{EventStarting, g.Name})
			}
		case nserv.PhaseReady:
			if cur.troubled {
				cur.stable = prev.stable + 1
				if cur.stable >= stableObservations {
					events = append(events, Event{EventRecovered, g.Name})
					cur.troubled = false
				}
			} else if prev.phase != nserv.PhaseReady {
				events = append(events, Event{EventReady, g.Name})
			}
		case nserv.PhaseUnresponsive, nserv.PhaseCrashed:
			if !cur.troubled {
				kind := EventCrashed
				if cur.phase == nserv.PhaseUnresponsive {
					kind = EventUnresponsive
				}
				events = append(events, Event{kind, g.Name})
			}
			cur.troubled = true
		}
		next[g.Name] = cur
	}

	m.games = next
	previous := m.interrupted
	m.interrupted = nil
	if operation, _, ok := snap.Interrupted(); ok {
		m.interrupted = &operation
		if previous == nil || *previous != operation {
			events = append(events, Event{EventInterrupted, operation.Game})
		}
	}
	// The first snapshot is only a reference: restarting the bot announces nothing.
	if first {
		return nil
	}
	// When another game starts, it says it all.
	if !started {
		events = append(events, stopped...)
	}
	return events
}
