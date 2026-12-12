package protocol

import (
	"encoding/json"

	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/ir"
)

const DaemonPath = "/v1/daemon"

type Envelope struct {
	ID      string          `json:"id,omitempty"`
	Type    MessageType     `json:"type"`
	Payload json.RawMessage `json:"payload,omitempty"`
}

type MessageType string

const (
	TypeHello        MessageType = "hello"
	TypeHeartbeat    MessageType = "heartbeat"
	TypeSessionState MessageType = "session.state"
	TypeSessionEvent MessageType = "session.event"

	TypeSessionEnsure  MessageType = "session.ensure"
	TypeSessionDeliver MessageType = "session.deliver"
	TypeSessionResolve MessageType = "session.resolve"
	TypeSessionStop    MessageType = "session.stop"

	TypeAck MessageType = "ack"
)

type Hello struct {
	MachineID     string                     `json:"machine_id"`
	MachineName   string                     `json:"machine_name"`
	DaemonVersion string                     `json:"daemon_version"`
	Runtimes      []RuntimeProbe             `json:"runtimes"`
	Sessions      map[string]ir.SessionState `json:"sessions,omitempty"`
}

type RuntimeProbe struct {
	Kind     ir.Kind      `json:"kind"`
	Version  string       `json:"version"`
	OK       bool         `json:"ok"`
	Problem  string       `json:"problem,omitempty"`
	Caps     ir.Caps      `json:"caps"`
	Commands []ir.Command `json:"commands,omitempty"`
}

type Heartbeat struct {
	Sessions map[string]ir.SessionState `json:"sessions"`
}

type SessionRole string

const (
	RoleWorker SessionRole = "worker"
	RoleSuper  SessionRole = "super"
)

type SessionEnsure struct {
	SessionID     string         `json:"session_id"`
	Agent         string         `json:"agent"`
	Role          SessionRole    `json:"role"`
	Task          string         `json:"task,omitempty"`
	AgentToken    string         `json:"agent_token"`
	Resume        *ir.SessionRef `json:"resume,omitempty"`
	Runtime       ir.Kind        `json:"runtime"`
	Workspace     Workspace      `json:"workspace"`
	Model         string         `json:"model,omitempty"`
	Effort        string         `json:"effort,omitempty"`
	Options       map[string]any `json:"options,omitempty"`
	Instructions  string         `json:"instructions,omitempty"`
	MaxConcurrent int            `json:"max_concurrent,omitempty"`
	LastSeq       uint64         `json:"last_seq,omitempty"`
}

type SessionDeliver struct {
	SessionID string
	Input     ir.Input
}

type SessionResolve struct {
	SessionID string                        `json:"session_id"`
	RequestID string                        `json:"request_id"`
	Decision  acp.RequestPermissionResponse `json:"decision"`
}

type SessionStop struct {
	SessionID string `json:"session_id"`
	Reason    string `json:"reason,omitempty"`
}

type SessionStateReport struct {
	SessionID string          `json:"session_id"`
	State     ir.SessionState `json:"state"`
	Ref       *ir.SessionRef  `json:"ref,omitempty"`
	Reason    string          `json:"reason,omitempty"`
}

type Channel string

const (
	ChannelReliable Channel = "reliable"
	ChannelLive     Channel = "live"
)

type SessionEvent struct {
	Channel Channel  `json:"channel"`
	Event   ir.Event `json:"event"`
}

const (
	AckAgentBusy      = "agent_busy"
	AckUnknownSession = "unknown_session"
)

type Ack struct {
	OK    bool   `json:"ok"`
	Code  string `json:"code,omitempty"`
	Error string `json:"error,omitempty"`
}

type Workspace struct {
	Kind WorkspaceKind `json:"kind"`
	Path string        `json:"path,omitempty"`
	Name string        `json:"name,omitempty"`
}

type WorkspaceKind string

const (
	WorkspaceLocal   WorkspaceKind = "local"
	WorkspaceManaged WorkspaceKind = "managed"
	WorkspaceSuper   WorkspaceKind = "super"
)

const ManagedRoot = "~/.solax/projects"
