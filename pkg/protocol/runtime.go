package protocol

type Kind string

const (
	KindPi     Kind = "pi"
	KindCodex  Kind = "codex"
	KindClaude Kind = "claude"
	KindAgy    Kind = "agy"
)

var BuiltinKinds = []Kind{KindPi, KindCodex, KindClaude, KindAgy}

func (k Kind) SupportsSessionConfig() bool {
	switch k {
	case KindPi, KindCodex, KindAgy, KindClaude:
		return true
	default:
		return false
	}
}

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

type InputMode string

const (
	ModePrompt    InputMode = "prompt"
	ModeSteer     InputMode = "steer"
	ModeFollowUp  InputMode = "follow_up"
	ModeNote      InputMode = "note"
	ModeInterrupt InputMode = "interrupt"
	ModeCommand   InputMode = "command"
)

type Caps struct {
	Native map[InputMode]bool `json:"native"`
}
