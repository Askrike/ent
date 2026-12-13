package claudelive

import (
	"strings"
	"time"
)

type Route string

const (
	RoutePaste   Route = "paste"
	RouteChannel Route = "channel"
	RouteWait    Route = "wait"
)

const (
	ReasonWorking     = "Claude is working"
	ReasonPermission  = "Claude is waiting for permission"
	ReasonQuestion    = "Claude is waiting for an answer"
	ReasonDraft       = "waiting for the terminal draft"
	ReasonUnconfirmed = "not confirmed yet"
	ReasonUnseen      = "typed into Claude's terminal, but its transcript never showed it, so båt did not type it again"
	ReasonNoPane      = "the session isn't in a tmux pane båt can reach"
)

const SettleTime = time.Second

type Situation struct {
	Kind       string
	Status     string
	WaitingFor string
	IdleFor    time.Duration
	Draft      string
	BoxRead    bool
	Attached   bool
	Channel    bool
}

func (s Situation) boxEmpty() bool {
	return s.BoxRead && s.Draft == ""
}

func notIdleReason(status, waitingFor string) string {
	if status != "waiting" {
		return ReasonWorking
	}
	if strings.Contains(waitingFor, "permission") {
		return ReasonPermission
	}
	return ReasonQuestion
}

func Decide(s Situation) (Route, string) {
	if s.Status != "idle" {
		return RouteWait, notIdleReason(s.Status, s.WaitingFor)
	}
	if s.IdleFor < SettleTime {
		return RouteWait, ReasonWorking
	}
	switch {
	case !s.Channel && s.boxEmpty():
		return RoutePaste, ""
	case !s.Channel:
		return RouteWait, ReasonDraft
	case s.Kind == "person" && s.boxEmpty() && !s.Attached:
		return RoutePaste, ""
	default:
		return RouteChannel, ""
	}
}
