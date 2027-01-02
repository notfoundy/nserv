package nserv

type Phase int

const (
	PhaseStopped Phase = iota
	PhaseStarting
	PhaseReady
	PhaseUnresponsive
	PhaseCrashed
)

// Phase sums up the state and the health of the container.
func (g Game) Phase() Phase {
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

func (p Phase) String() string {
	switch p {
	case PhaseStarting:
		return "starting"
	case PhaseReady:
		return "running"
	case PhaseUnresponsive:
		return "not responding"
	case PhaseCrashed:
		return "crashed"
	}
	return "stopped"
}
