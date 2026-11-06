package domain

type Status string

const (
	StatusQueued   Status = "queued"
	StatusStarting Status = "starting"
	StatusRunning  Status = "running"
	StatusIdle     Status = "idle"
	StatusStopped  Status = "stopped"
)

func (s Status) Working() bool {
	return s == StatusQueued || s == StatusStarting || s == StatusRunning
}

func (s Status) Live() bool {
	return s == StatusStarting || s == StatusRunning || s == StatusIdle
}

func (s Status) ModelFacing() string {
	if s.Working() {
		return "running"
	}
	return "inactive"
}

type Mode string

const (
	ModeRoot  Mode = "root"
	ModeFresh Mode = "fresh"
	ModeFork  Mode = "fork"
)

type StopReason string

const (
	StopCompleted StopReason = "completed"
	StopAborted   StopReason = "aborted"
	StopMaxTokens StopReason = "max-tokens"
	StopRefusal   StopReason = "refusal"
	StopError     StopReason = "error"
)

func StopReasonFromPi(reason string) StopReason {
	switch reason {
	case "aborted":
		return StopAborted
	case "length":
		return StopMaxTokens
	case "error":
		return StopError
	default:
		return StopCompleted
	}
}
