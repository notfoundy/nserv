package main

import (
	"slices"
	"strings"
	"testing"

	"nserv/internal/nserv"
)

// snap makes the first game that is not stopped the active one.
func snap(games ...nserv.Game) nserv.Snapshot {
	s := nserv.Snapshot{Games: games}
	for _, g := range games {
		if g.Phase() != nserv.PhaseStopped {
			s.ActiveName = g.Name
			break
		}
	}
	return s
}

func game(name, state, health string, restarts int) nserv.Game {
	return nserv.Game{Name: name, Label: "Game " + strings.ToUpper(name), State: state, Health: health, Restarts: restarts}
}

func TestObserve(t *testing.T) {
	absent := game("a", "absent", "none", 0)
	starting := game("a", "running", "starting", 0)
	ready := game("a", "running", "healthy", 0)
	restarted := func(n int) nserv.Game { return game("a", "running", "healthy", n) }
	bAbsent := game("b", "absent", "none", 0)
	bStarting := game("b", "running", "starting", 0)

	tests := []struct {
		name  string
		snaps []nserv.Snapshot
		want  []Event
	}{
		{"first snapshot is silent", []nserv.Snapshot{snap(ready)}, nil},
		{"start", []nserv.Snapshot{snap(absent), snap(starting), snap(starting), snap(ready), snap(ready)},
			[]Event{{EventStarting, "a"}, {EventReady, "a"}}},
		{"no healthcheck", []nserv.Snapshot{snap(absent), snap(game("a", "running", "none", 0))},
			[]Event{{EventReady, "a"}}},
		{"stop", []nserv.Snapshot{snap(ready), snap(absent)}, []Event{{EventStopped, "a"}}},
		{"switch only announces the new game", []nserv.Snapshot{snap(ready, bAbsent), snap(absent, bStarting)},
			[]Event{{EventStarting, "b"}}},
		{"busy is ignored", []nserv.Snapshot{snap(ready),
			{Busy: true, Games: []nserv.Game{game("a", "exited", "none", 0)}}, snap(ready)}, nil},
		{"restart after an update", []nserv.Snapshot{snap(ready), snap(starting), snap(ready)},
			[]Event{{EventReady, "a"}}},
		{"crash", []nserv.Snapshot{snap(ready), snap(game("a", "exited", "none", 0))},
			[]Event{{EventCrashed, "a"}}},
		{"unresponsive", []nserv.Snapshot{snap(ready), snap(game("a", "running", "unhealthy", 0))},
			[]Event{{EventUnresponsive, "a"}}},
		{"crash loop is announced once", []nserv.Snapshot{snap(ready), snap(restarted(1)), snap(restarted(1)),
			snap(restarted(2)), snap(game("a", "restarting", "none", 3)), snap(restarted(3)), snap(restarted(4))},
			[]Event{{EventCrashed, "a"}}},
		{"recovery", []nserv.Snapshot{snap(ready), snap(restarted(1)), snap(restarted(1)), snap(restarted(1)),
			snap(restarted(1)), snap(restarted(1)), snap(restarted(1))},
			[]Event{{EventCrashed, "a"}, {EventRecovered, "a"}}},
	}
	cut := func(name, game string, games ...nserv.Game) nserv.Snapshot {
		s := snap(games...)
		s.Operation = &nserv.Operation{Name: name, Game: game}
		return s
	}
	busy := cut("update", "a", ready)
	busy.Busy = true
	tests = append(tests, []struct {
		name  string
		snaps []nserv.Snapshot
		want  []Event
	}{
		{"interruption is announced once", []nserv.Snapshot{snap(ready), busy, cut("update", "a", ready), cut("update", "a", ready)},
			[]Event{{EventInterrupted, "a"}}},
		{"interruption before the bot", []nserv.Snapshot{cut("update", "a", ready), cut("update", "a", ready)}, nil},
		{"another interruption", []nserv.Snapshot{cut("update", "a", ready), cut("stop", "a", ready), snap(ready), cut("stop", "a", ready)},
			[]Event{{EventInterrupted, "a"}, {EventInterrupted, "a"}}},
	}...)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var m Monitor
			var got []Event
			for _, s := range tt.snaps {
				got = append(got, m.Observe(s)...)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("got %v, want %v", got, tt.want)
			}
		})
	}
}
