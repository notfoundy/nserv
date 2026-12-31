package main

import (
	"slices"
	"testing"
)

func snap(games ...Game) Snapshot { return Snapshot{Games: games} }

func game(name, state, health string, restarts int) Game {
	return Game{Name: name, State: state, Health: health, Restarts: restarts}
}

func TestObserve(t *testing.T) {
	absent := game("a", "absent", "none", 0)
	starting := game("a", "running", "starting", 0)
	ready := game("a", "running", "healthy", 0)
	restarted := func(n int) Game { return game("a", "running", "healthy", n) }
	bAbsent := game("b", "absent", "none", 0)
	bStarting := game("b", "running", "starting", 0)

	tests := []struct {
		name  string
		snaps []Snapshot
		want  []Event
	}{
		{"first snapshot is silent", []Snapshot{snap(ready)}, nil},
		{"start", []Snapshot{snap(absent), snap(starting), snap(starting), snap(ready), snap(ready)},
			[]Event{{EventStarting, "a"}, {EventReady, "a"}}},
		{"no healthcheck", []Snapshot{snap(absent), snap(game("a", "running", "none", 0))},
			[]Event{{EventReady, "a"}}},
		{"stop", []Snapshot{snap(ready), snap(absent)}, []Event{{EventStopped, "a"}}},
		{"switch only announces the new game", []Snapshot{snap(ready, bAbsent), snap(absent, bStarting)},
			[]Event{{EventStarting, "b"}}},
		{"busy is ignored", []Snapshot{snap(ready),
			{Busy: true, Games: []Game{game("a", "exited", "none", 0)}}, snap(ready)}, nil},
		{"restart after an update", []Snapshot{snap(ready), snap(starting), snap(ready)},
			[]Event{{EventReady, "a"}}},
		{"crash", []Snapshot{snap(ready), snap(game("a", "exited", "none", 0))},
			[]Event{{EventCrashed, "a"}}},
		{"unresponsive", []Snapshot{snap(ready), snap(game("a", "running", "unhealthy", 0))},
			[]Event{{EventUnresponsive, "a"}}},
		{"crash loop is announced once", []Snapshot{snap(ready), snap(restarted(1)), snap(restarted(1)),
			snap(restarted(2)), snap(game("a", "restarting", "none", 3)), snap(restarted(3)), snap(restarted(4))},
			[]Event{{EventCrashed, "a"}}},
		{"recovery", []Snapshot{snap(ready), snap(restarted(1)), snap(restarted(1)), snap(restarted(1)),
			snap(restarted(1)), snap(restarted(1)), snap(restarted(1))},
			[]Event{{EventCrashed, "a"}, {EventRecovered, "a"}}},
	}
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

func TestEveryEventAndPhaseHasText(t *testing.T) {
	for kind := EventStarting; kind <= EventRecovered; kind++ {
		if len(eventLines[kind]) == 0 {
			t.Errorf("no line for event %d", kind)
		}
	}
	for phase := PhaseStopped; phase <= PhaseCrashed; phase++ {
		if phaseLabels[phase] == "" {
			t.Errorf("no label for phase %d", phase)
		}
	}
}
