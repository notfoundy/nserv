package main

import (
	"fmt"
	"math/rand/v2"
)

// Everything Saba-chan says. The facts (game, state, error) always stay explicit; only the tone
// around them varies.

var eventLines = map[EventKind][]string{
	EventStarting: {
		"**%s** is starting. It takes the time it takes, staring at me won't help.",
		"**%s** is starting. I'll say when it's ready. Not that I was going to wait for it.",
	},
	EventReady: {
		"**%s** is ready. I had some free time, that's all.",
		"**%s** is ready. You could at least pretend to be impressed.",
		"**%s** is ready. Go on, don't make it wait.",
	},
	EventStopped: {
		"**%s** is stopped. Finally, some quiet.",
		"**%s** is stopped. Get some sleep. That's an observation, not concern.",
	},
	EventCrashed: {
		"**%s** crashed. I'm keeping an eye on it. Someone has to.",
		"**%s** crashed. It wasn't me. I'll tell you if it comes back.",
	},
	EventUnresponsive: {
		"**%s** is running but not responding. I already tried glaring at it.",
	},
	EventRecovered: {
		"**%s** is stable again. I wasn't worried.",
		"**%s** is stable again. You can stop holding your breath.",
	},
}

func eventLine(e Event) string {
	lines := eventLines[e.Kind]
	return fmt.Sprintf(lines[rand.IntN(len(lines))], e.Game)
}

var phaseLabels = map[Phase]string{
	PhaseStopped:      "stopped",
	PhaseStarting:     "starting",
	PhaseReady:        "ready",
	PhaseUnresponsive: "running, but not responding",
	PhaseCrashed:      "crashed",
}

const (
	lineStatusIntro  = "Here. I was looking at it anyway."
	lineNoGames      = "No games are set up."
	lineBusy         = "Another operation is already running. One thing at a time."
	lineNotAllowed   = "You don't have the role for that. I don't make the rules. Well, not this one."
	lineNoActive     = "No game is active, so there is nothing to do."
	lineCancelled    = "Cancelled. Make up your mind next time."
	lineAccepted     = "Fine. Follow along in <#%s>."
	lineStatusFailed = "I couldn't read the state of the servers. Details are in my logs."
	lineUnknownGame  = "I don't know that game. Pick one from the list."
	lineActive       = "**%s** is already active. Look before you ask."

	lineConfirmSwitch = "Switch to **%s**? The active game will be stopped and backed up, and anyone playing will be disconnected."
	lineConfirmStop   = "Stop and back up **%s**? Anyone playing will be disconnected."
	lineConfirmUpdate = "Back up, update and restart **%s**? Anyone playing will be disconnected."

	lineLaunchSwitch = "%s asked for a switch to **%s**. Fine, I'm on it."
	lineLaunchStop   = "%s asked me to stop **%s**. Backing it up first, obviously."
	lineLaunchUpdate = "%s asked for an update of **%s**. Backing it up first, obviously."

	lineUpdated = "**%s** is updated and restarting. You're welcome."
	lineFailed  = "The %s of **%s** failed. I'm as annoyed as you are."
)
