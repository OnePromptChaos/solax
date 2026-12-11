package ir

import (
	"encoding/json"
	"time"
)

type Kind string

const (
	KindPi     Kind = "pi"
	KindCodex  Kind = "codex"
	KindClaude Kind = "claude"
	KindAgy    Kind = "agy"
)

var BuiltinKinds = []Kind{KindPi, KindCodex, KindClaude, KindAgy}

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
	SessionWaiting  SessionState = "waiting"
	SessionExited   SessionState = "exited"
)

type EventType string

const (
	SessionStarted     EventType = "session.started"
	SessionUpdated     EventType = "session.updated"
	SessionReset       EventType = "session.reset"
	SessionExitedEvent EventType = "session.exited"
	TurnStarted        EventType = "turn.started"
	TurnCompleted      EventType = "turn.completed"
	CommandCompleted   EventType = "command.completed"
	ItemStarted        EventType = "item.started"
	ItemDelta          EventType = "item.delta"
	ItemCompleted      EventType = "item.completed"
	RequestOpened      EventType = "request.opened"
	RequestResolved    EventType = "request.resolved"
	UsageUpdated       EventType = "usage.updated"
	NoticeEmitted      EventType = "notice"
)

func (t EventType) Reliable() bool { return t != ItemDelta }

type Event struct {
	Seq       uint64          `json:"seq"`
	SessionID string          `json:"session_id"`
	TurnID    string          `json:"turn_id,omitempty"`
	At        time.Time       `json:"at"`
	Type      EventType       `json:"type"`
	Session   *SessionInfo    `json:"session,omitempty"`
	Item      *Item           `json:"item,omitempty"`
	Chunk     *Chunk          `json:"delta,omitempty"`
	Turn      *Turn           `json:"turn,omitempty"`
	Request   *Request        `json:"request,omitempty"`
	Usage     *Usage          `json:"usage,omitempty"`
	Notice    *Notice         `json:"notice,omitempty"`
	Raw       json.RawMessage `json:"raw,omitempty"`
}

type SessionInfo struct {
	Ref      SessionRef `json:"ref"`
	Model    string     `json:"model,omitempty"`
	Tools    []string   `json:"tools,omitempty"`
	Caps     *Caps      `json:"caps,omitempty"`
	Commands []Command  `json:"commands,omitempty"`
	ExitCode *int       `json:"exit_code,omitempty"`
	Reason   string     `json:"reason,omitempty"`
}

type CommandSource string

const (
	CommandBuiltin   CommandSource = "builtin"
	CommandExtension CommandSource = "extension"
	CommandPrompt    CommandSource = "prompt"
	CommandSkill     CommandSource = "skill"
)

type CommandScope string

const (
	CommandScopeAll   CommandScope = ""
	CommandScopeSuper CommandScope = "super"
)

const UnsupportedTerminal = "requires an interactive terminal"

type Command struct {
	Name        string        `json:"name"`
	Description string        `json:"description,omitempty"`
	ArgsHint    string        `json:"args_hint,omitempty"`
	Aliases     []string      `json:"aliases,omitempty"`
	Source      CommandSource `json:"source,omitempty"`
	Scope       CommandScope  `json:"scope,omitempty"`
	Resets      bool          `json:"resets,omitempty"`
	Unsupported string        `json:"unsupported,omitempty"`
}

func (c Command) Supported() bool { return c.Unsupported == "" }

func (c Command) Allowed(scope CommandScope) bool {
	return c.Scope != CommandScopeSuper || scope == CommandScopeSuper
}

type ItemKind string

const (
	ItemUserMessage  ItemKind = "user_message"
	ItemAgentMessage ItemKind = "agent_message"
	ItemReasoning    ItemKind = "reasoning"
	ItemToolCall     ItemKind = "tool_call"
	ItemPlan         ItemKind = "plan"
	ItemCompaction   ItemKind = "compaction"
)

type ItemStatus string

const (
	StatusInProgress  ItemStatus = "in_progress"
	StatusCompleted   ItemStatus = "completed"
	StatusFailed      ItemStatus = "failed"
	StatusDeclined    ItemStatus = "declined"
	StatusInterrupted ItemStatus = "interrupted"
)

type Item struct {
	ID       string     `json:"id"`
	ParentID string     `json:"parent_id,omitempty"`
	Kind     ItemKind   `json:"kind"`
	Status   ItemStatus `json:"status"`
	Text     string     `json:"text,omitempty"`
	Tool     *ToolCall  `json:"tool,omitempty"`
	Native   string     `json:"native,omitempty"`
}

type ToolClass string

const (
	ToolShell      ToolClass = "shell"
	ToolFileRead   ToolClass = "file_read"
	ToolFileSearch ToolClass = "file_search"
	ToolFileChange ToolClass = "file_change"
	ToolMCP        ToolClass = "mcp"
	ToolWeb        ToolClass = "web"
	ToolSubagent   ToolClass = "subagent"
	ToolScript     ToolClass = "script"
	ToolOther      ToolClass = "other"
)

type ToolCall struct {
	Name      string          `json:"name"`
	Class     ToolClass       `json:"class"`
	Input     json.RawMessage `json:"input,omitempty"`
	Output    string          `json:"output,omitempty"`
	OutputRef string          `json:"output_ref,omitempty"`
	ExitCode  *int            `json:"exit_code,omitempty"`
	Files     []FileChange    `json:"files,omitempty"`
}

type FileChange struct {
	Path string `json:"path"`
	Op   string `json:"op"`
	Diff string `json:"diff,omitempty"`
}

type Delta struct {
	ItemID string `json:"item_id"`
	Kind   string `json:"kind"`
	Text   string `json:"text"`
}

type TurnCause string

const (
	CauseInput TurnCause = "input"
	CauseAuto  TurnCause = "auto"
)

type TurnStatus string

const (
	TurnOK          TurnStatus = "completed"
	TurnInterrupted TurnStatus = "interrupted"
	TurnFailed      TurnStatus = "failed"
)

type Turn struct {
	Answer *string `json:"answer,omitempty"`

	Cause  TurnCause  `json:"cause,omitempty"`
	Status TurnStatus `json:"status,omitempty"`
	Error  *Error     `json:"error,omitempty"`
	Usage  *Usage     `json:"usage,omitempty"`
}

type RequestKind string

const (
	RequestApproval RequestKind = "approval"
	RequestQuestion RequestKind = "question"
)

type Request struct {
	ID      string      `json:"id"`
	ItemID  string      `json:"item_id,omitempty"`
	Kind    RequestKind `json:"kind"`
	Tool    *ToolCall   `json:"tool,omitempty"`
	Prompt  string      `json:"prompt,omitempty"`
	Options []string    `json:"options,omitempty"`
}

type Decision struct {
	Choice string `json:"choice"`
	Reason string `json:"reason,omitempty"`
}

type Usage struct {
	Input      int64   `json:"input"`
	Output     int64   `json:"output"`
	CacheRead  int64   `json:"cache_read,omitempty"`
	CacheWrite int64   `json:"cache_write,omitempty"`
	CostUSD    float64 `json:"cost_usd,omitempty"`
}

const NoticeInputDropped = "input_dropped"

type Notice struct {
	Level   string `json:"level"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

type Error struct {
	Code    string `json:"code,omitempty"`
	Message string `json:"message"`
}
