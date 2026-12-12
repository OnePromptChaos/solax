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
	Native   map[InputMode]bool `json:"native"`
	Requests bool               `json:"requests"`
	Deltas   bool               `json:"deltas"`
	Subagent bool               `json:"subagent"`
}
