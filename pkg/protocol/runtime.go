package protocol

import (
	"regexp"
	"strings"
)

var runtimeNameRE = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)

func ValidRuntimeName(name string) bool { return runtimeNameRE.MatchString(name) }

func ValidEnvKey(key string) bool {
	return key != "" && !strings.ContainsAny(key, "=\x00 \t\r\n")
}

func ValidEnvValue(value string) bool {
	return !strings.ContainsRune(value, '\x00')
}

type Kind string

const (
	KindPi     Kind = "pi"
	KindCodex  Kind = "codex"
	KindClaude Kind = "claude"
	KindAgy    Kind = "agy"
)

var BuiltinKinds = []Kind{KindPi, KindCodex, KindClaude, KindAgy}

func (k Kind) SupportsSessionConfig() bool {
	return k != ""
}

func (k Kind) EffortLevels() []string {
	switch k {
	case KindPi:
		return []string{"off", "minimal", "low", "medium", "high", "xhigh", "max"}
	case KindCodex:
		return []string{"minimal", "low", "medium", "high", "xhigh", "max"}
	case KindAgy:
		return []string{"none", "minimal", "low", "medium", "high", "xhigh", "max"}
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

type RuntimeConfig struct {
	Binary string            `toml:"binary,omitempty" json:"binary,omitempty"`
	Env    map[string]string `toml:"env,omitempty" json:"env,omitempty"`
}

func (c RuntimeConfig) IsZero() bool {
	return strings.TrimSpace(c.Binary) == "" && len(c.Env) == 0
}

type MachineRuntimeConfigs struct {
	Runtimes map[Kind]RuntimeConfig `json:"runtimes"`
}

type UpdateRuntimeConfigRequest struct {
	Runtime Kind              `json:"runtime,omitempty"`
	Binary  string            `json:"binary,omitempty"`
	Env     map[string]string `json:"env,omitempty"`
}

type UpdateRuntimeConfigResponse struct {
	Runtime  Kind           `json:"runtime"`
	Config   RuntimeConfig  `json:"config"`
	Runtimes []RuntimeProbe `json:"runtimes"`
}
