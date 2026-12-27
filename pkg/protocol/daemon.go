package protocol

import "github.com/austiecodes/solax/pkg/command"

const DaemonPath = "/v1/daemon"

type MachineInfo struct {
	MachineID     string                  `json:"machineId,omitzero"`
	MachineName   string                  `json:"machineName,omitzero"`
	DaemonVersion string                  `json:"-"`
	Home          string                  `json:"home,omitzero"`
	DataDir       string                  `json:"dataDir,omitzero"`
	Runtimes      []RuntimeProbe          `json:"runtimes"`
	Sessions      map[string]SessionState `json:"-"`
}

type ModelInfo struct {
	ID            string   `json:"id"`
	Name          string   `json:"name,omitempty"`
	Provider      string   `json:"provider,omitempty"`
	Description   string   `json:"description,omitempty"`
	Efforts       []string `json:"efforts,omitempty"`
	DefaultEffort string   `json:"default_effort,omitempty"`
	NoEffort      bool     `json:"no_effort,omitempty"`
	Default       bool     `json:"default,omitempty"`
}

type RuntimeProbe struct {
	Kind     Kind              `json:"kind"`
	Version  string            `json:"version"`
	OK       bool              `json:"ok"`
	Problem  string            `json:"problem,omitempty"`
	Caps     Caps              `json:"caps"`
	Commands []command.Command `json:"commands,omitempty"`
	Models   []ModelInfo       `json:"models,omitempty"`
}

type SessionRole string

const (
	RoleWorker      SessionRole = "worker"
	RoleInteractive SessionRole = "interactive"
)

type SessionStart struct {
	SessionID     string         `json:"requestedId,omitzero"`
	TargetKind    TargetKind     `json:"target_kind,omitempty"`
	Bot           string         `json:"bot,omitempty"`
	BotID         string         `json:"bot_id,omitempty"`
	SlotKey       string         `json:"slot_key,omitempty"`
	Role          SessionRole    `json:"role"`
	Task          string         `json:"task,omitempty"`
	AgentToken    string         `json:"agent_token"`
	Resume        *SessionRef    `json:"resume,omitempty"`
	Runtime       Kind           `json:"runtime"`
	Workspace     Workspace      `json:"workspace"`
	Model         string         `json:"-"`
	Effort        string         `json:"-"`
	Options       map[string]any `json:"options,omitempty"`
	Instructions  string         `json:"-"`
	MaxConcurrent int            `json:"max_concurrent,omitempty"`
	LastSeq       uint64         `json:"last_seq,omitempty"`
}

func (s SessionStart) Slot() string {
	if s.SlotKey != "" {
		return s.SlotKey
	}
	if s.BotID != "" {
		return "bot:" + s.BotID
	}
	if s.Bot != "" {
		return "bot:" + s.Bot
	}
	return "direct:" + string(s.Runtime)
}

type Channel string

const (
	ChannelReliable Channel = "reliable"
	ChannelLive     Channel = "live"
)

type Workspace struct {
	Kind WorkspaceKind `json:"kind"`
	Path string        `json:"path,omitempty"`
	Name string        `json:"name,omitempty"`
}

type WorkspaceKind string

const (
	WorkspaceLocal   WorkspaceKind = "local"
	WorkspaceManaged WorkspaceKind = "managed"
)

const ManagedRoot = "~/.solax/projects"
