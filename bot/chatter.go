package main

import (
	"math/rand/v2"
	"slices"
	"sync"
	"time"
)

const (
	remarkOdds     = 3 // one message out of three, when a context applies
	spamWindow     = 5 * time.Minute
	spamCommands   = 4
	crashWindow    = 24 * time.Hour
	comebackAfter  = 3 * 24 * time.Hour
	nudgeRecentUse = 3 * time.Hour
	nudgeOdds      = 60 // per observation, every 30 s: about half an hour after 1 a.m.
)

// Moment is what Saba-chan knows when she speaks.
type Moment struct {
	Now      time.Time
	Commands int           // by the same person, within spamWindow
	Crashes  int           // of the game that just crashed, within crashWindow
	Away     time.Duration // time without any game, when one starts
}

func isNight(t time.Time) bool { return t.Hour() >= 1 && t.Hour() < 6 }

// contexts tells when the "chatter.<name>" messages apply.
var contexts = map[string]func(Moment) bool{
	"night":  func(m Moment) bool { return isNight(m.Now) },
	"early":  func(m Moment) bool { return m.Now.Hour() >= 6 && m.Now.Hour() < 8 },
	"friday": func(m Moment) bool { return m.Now.Weekday() == time.Friday && m.Now.Hour() >= 18 },
	"weekend": func(m Moment) bool {
		day := m.Now.Weekday()
		return (day == time.Saturday || day == time.Sunday) && m.Now.Hour() >= 8
	},
	"spam":        func(m Moment) bool { return m.Commands >= spamCommands },
	"crash_again": func(m Moment) bool { return m.Crashes >= 2 },
	"comeback":    func(m Moment) bool { return m.Away >= comebackAfter },
}

// Chatter picks the occasional remark added to a message.
type Chatter struct {
	speaker *Speaker
	intn    func(int) int

	mu        sync.Mutex
	last      string
	lastNudge time.Time
}

func NewChatter(speaker *Speaker) *Chatter {
	return &Chatter{speaker: speaker, intn: rand.IntN}
}

// With adds a remark to text, or returns it unchanged.
func (c *Chatter) With(text string, m Moment) string {
	var ids []string
	for name, applies := range contexts {
		// Small talk about the weekend would be out of place under a crash.
		if m.Crashes > 0 && name != "crash_again" {
			continue
		}
		if applies(m) {
			ids = append(ids, c.speaker.variants["chatter."+name]...)
		}
	}
	slices.Sort(ids)

	c.mu.Lock()
	defer c.mu.Unlock()
	ids = slices.DeleteFunc(ids, func(id string) bool { return id == c.last })
	if len(ids) == 0 || c.intn(remarkOdds) != 0 {
		return text
	}
	c.last = ids[c.intn(len(ids))]
	return text + "\n" + c.speaker.render(c.last, Params{"Time": m.Now.Format("15:04")})
}

// Nudge returns a message to send on its own, at most once a night, or "". The bot can't tell who
// is playing: a running game and a recent command are the best hint that someone is awake.
func (c *Chatter) Nudge(now, lastUse time.Time, game string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !isNight(now) || now.Sub(lastUse) > nudgeRecentUse || now.Sub(c.lastNudge) < 12*time.Hour {
		return ""
	}
	if c.intn(nudgeOdds) != 0 {
		return ""
	}
	c.lastNudge = now
	return c.speaker.Say("nudge.night", Params{"Time": now.Format("15:04"), "Game": game})
}
