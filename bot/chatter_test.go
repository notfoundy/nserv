package main

import (
	"slices"
	"strings"
	"testing"
	"time"
)

func TestContexts(t *testing.T) {
	at := func(day, hour int) Moment { // 2026-12-28 is a Monday
		return Moment{Now: time.Date(2026, 12, 28+day, hour, 0, 0, 0, time.UTC)}
	}
	noon := at(0, 12)
	tests := []struct {
		name   string
		moment Moment
		want   []string
	}{
		{"monday noon", noon, nil},
		{"1 a.m.", at(0, 1), []string{"night"}},
		{"midnight", at(0, 0), nil},
		{"6 a.m.", at(0, 6), []string{"early"}},
		{"friday evening", at(4, 20), []string{"friday"}},
		{"saturday", at(5, 15), []string{"weekend"}},
		{"spam", Moment{Now: noon.Now, Commands: 4}, []string{"spam"}},
		{"second crash", Moment{Now: noon.Now, Crashes: 2}, []string{"crash_again"}},
		{"comeback", Moment{Now: noon.Now, Away: 100 * time.Hour}, []string{"comeback"}},
	}
	for _, tt := range tests {
		var got []string
		for name, applies := range contexts {
			if applies(tt.moment) {
				got = append(got, name)
			}
		}
		if !slices.Equal(got, tt.want) {
			t.Errorf("%s: got %v, want %v", tt.name, got, tt.want)
		}
	}
}

func TestRemarks(t *testing.T) {
	c := NewChatter(speaker(t, "en"))
	night := Moment{Now: time.Date(2026, 12, 30, 2, 14, 0, 0, time.UTC)}
	c.intn = func(int) int { return 1 }
	if got := c.With("x", night); got != "x" {
		t.Errorf("no remark expected, got %q", got)
	}
	c.intn = func(int) int { return 0 }
	first, second := c.With("x", night), c.With("x", night)
	if !strings.Contains(first, "02:14") || first == second {
		t.Errorf("got %q then %q", first, second)
	}
	weekendCrash := Moment{Now: time.Date(2027, 1, 2, 15, 0, 0, 0, time.UTC), Crashes: 1}
	if got := c.With("x", weekendCrash); got != "x" {
		t.Errorf("a first crash gets no small talk, got %q", got)
	}
}

func TestNudgeNeedsSomeoneAround(t *testing.T) {
	c := NewChatter(speaker(t, "en"))
	c.intn = func(int) int { return 0 }
	night := time.Date(2026, 12, 30, 2, 0, 0, 0, time.UTC)
	if got := c.Nudge(night, night.Add(-4*time.Hour), "a"); got != "" {
		t.Errorf("nobody around, got %q", got)
	}
	if got := c.Nudge(night.Add(12*time.Hour), night.Add(12*time.Hour), "a"); got != "" {
		t.Errorf("not at night, got %q", got)
	}
}
