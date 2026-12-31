package main

type Phase int

const (
	PhaseStopped Phase = iota
	PhaseStarting
	PhaseReady
	PhaseUnresponsive
	PhaseCrashed
)

func phaseOf(g Game) Phase {
	switch g.State {
	case "absent", "created", "removing", "stopping":
		return PhaseStopped
	case "running":
		switch g.Health {
		case "starting":
			return PhaseStarting
		case "unhealthy":
			return PhaseUnresponsive
		}
		return PhaseReady
	case "paused":
		return PhaseUnresponsive
	}
	return PhaseCrashed
}

type EventKind int

const (
	EventStarting EventKind = iota
	EventReady
	EventStopped
	EventCrashed
	EventUnresponsive
	EventRecovered
)

type Event struct {
	Kind EventKind
	Game string
}

// A game that crashes in a loop can look ready between two crashes, so recovery is only announced
// after this many good observations in a row.
const stableObservations = 4

type tracked struct {
	phase    Phase
	restarts int
	troubled bool
	stable   int
}

// Monitor turns successive snapshots into events worth announcing.
type Monitor struct {
	games map[string]tracked
}

func (m *Monitor) Observe(snap Snapshot) []Event {
	// The states seen in the middle of a switch are meaningless; compare once it is over.
	if snap.Busy {
		return nil
	}
	first := m.games == nil
	next := make(map[string]tracked, len(snap.Games))
	var events, stopped []Event
	started := false

	for _, g := range snap.Games {
		prev, known := m.games[g.Name]
		cur := tracked{phase: phaseOf(g), restarts: g.Restarts, troubled: prev.troubled}
		// The engine may have restarted a crashed game between two observations.
		if known && cur.phase != PhaseStopped && g.Restarts > prev.restarts {
			cur.phase = PhaseCrashed
		}
		if prev.phase == PhaseStopped && cur.phase != PhaseStopped {
			started = true
		}

		switch cur.phase {
		case PhaseStopped:
			if prev.phase != PhaseStopped {
				stopped = append(stopped, Event{EventStopped, g.Name})
			}
			cur.troubled = false
		case PhaseStarting:
			if prev.phase == PhaseStopped {
				events = append(events, Event{EventStarting, g.Name})
			}
		case PhaseReady:
			if cur.troubled {
				cur.stable = prev.stable + 1
				if cur.stable >= stableObservations {
					events = append(events, Event{EventRecovered, g.Name})
					cur.troubled = false
				}
			} else if prev.phase != PhaseReady {
				events = append(events, Event{EventReady, g.Name})
			}
		case PhaseUnresponsive, PhaseCrashed:
			if !cur.troubled {
				kind := EventCrashed
				if cur.phase == PhaseUnresponsive {
					kind = EventUnresponsive
				}
				events = append(events, Event{kind, g.Name})
			}
			cur.troubled = true
		}
		next[g.Name] = cur
	}

	m.games = next
	// The first snapshot is only a reference: restarting the bot announces nothing.
	if first {
		return nil
	}
	// During a switch, the new game says it all.
	if !started {
		events = append(events, stopped...)
	}
	return events
}
