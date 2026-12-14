package protocol

// Kind names an agent runtime that a daemon can start.
type Kind string

const (
	KindPi     Kind = "pi"
	KindCodex  Kind = "codex"
	KindClaude Kind = "claude"
	KindAgy    Kind = "agy"
)

var BuiltinKinds = []Kind{KindPi, KindCodex, KindClaude, KindAgy}

// SupportsSessionConfig reports whether a runtime supports changing model and
// effort within an existing session.
func (k Kind) SupportsSessionConfig() bool {
	switch k {
	case KindPi, KindCodex, KindAgy, KindClaude:
		return true
	default:
		return false
	}
}

// EffortLevels returns the supported effort or thinking levels for k, in order.
func (k Kind) EffortLevels() []string {
	switch k {
	case KindPi:
		return []string{"off", "minimal", "low", "medium", "high", "xhigh", "max"}
	case KindCodex:
		return []string{"minimal", "low", "medium", "high", "xhigh", "max"}
	case KindAgy:
		return []string{"none", "low", "medium", "high", "xhigh", "max"}
	default:
		return []string{"low", "medium", "high", "xhigh", "max"}
	}
}

// SessionRef locates the native session of a runtime, so that a daemon can
// resume it.
type SessionRef struct {
	Kind     Kind   `json:"kind"`
	NativeID string `json:"native_id"`
	Path     string `json:"path,omitempty"`
}

type SessionState string

const (
	SessionStarting SessionState = "starting"
	SessionIdle     SessionState = "idle"
	SessionBusy     SessionState = "busy"
	SessionExited   SessionState = "exited"
)

// InputMode tells a session how to take an input while it works.
type InputMode string

const (
	ModePrompt    InputMode = "prompt"
	ModeSteer     InputMode = "steer"
	ModeFollowUp  InputMode = "follow_up"
	ModeNote      InputMode = "note"
	ModeInterrupt InputMode = "interrupt"
	ModeCommand   InputMode = "command"
)

// Caps lists what a runtime does natively. Solax emulates an input mode that
// is not native.
type Caps struct {
	Native map[InputMode]bool `json:"native"`
}
