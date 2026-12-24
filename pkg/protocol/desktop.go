package protocol

import (
	"encoding/json"
	"time"

	acp "github.com/austiecodes/solax/pkg/acp/v2"
)

const (
	ACPPath           = "/v1/acp"
	ACPDesktopVersion = 2
	ACPPushMethod     = "_solax/push"
	ACPAnswerMethod   = "_solax/answer_result"
	ACPDesktopKey     = "solax.dev/desktop"
	ACPStopTaskKey    = "solax.dev/stopTask"
	ACPObjectKey      = "solax.dev/object"
	ACPRuntimeKey     = "solax.dev/runtime"
	ACPSetupKey       = "solax.dev/setup"
	ACPTargetKey      = "solax.dev/target"
	ACPResultKey      = "solax.dev/result"
	ACPQuestionKey    = "solax.dev/step"
	ACPConfigKey      = "solax.dev/config"
)

func PublicSessionID(kind, id string) string { return kind + "/" + id }

type ACPDesktop struct {
	Version int  `json:"version"`
	Watch   bool `json:"watch,omitzero"`
}

type ACPObject struct {
	Kind        string     `json:"kind"`
	ID          string     `json:"id"`
	ParentID    string     `json:"parentId,omitzero"`
	RootID      string     `json:"rootId"`
	RuntimeID   string     `json:"runtimeId,omitzero"`
	Code        string     `json:"code,omitzero"`
	ProjectID   string     `json:"projectId,omitzero"`
	TargetKind  TargetKind `json:"targetKind,omitzero"`
	BotID       string     `json:"botId,omitzero"`
	Bot         string     `json:"bot,omitzero"`
	MachineID   string     `json:"machineId,omitzero"`
	Machine     string     `json:"machine,omitzero"`
	Runtime     Kind       `json:"runtime,omitzero"`
	RequestedBy string     `json:"requestedBy,omitzero"`
	State       string     `json:"state,omitzero"`
	CreatedAt   time.Time  `json:"createdAt,omitzero"`
	Default     bool       `json:"default,omitzero"`
	Busy        bool       `json:"busy,omitzero"`
	Queued      bool       `json:"queued,omitzero"`
	ReadOnly    bool       `json:"readOnly,omitzero"`
}

type ACPRuntime struct {
	ID  string `json:"id"`
	Seq uint64 `json:"seq"`
}

type ACPSetup struct {
	Default      bool   `json:"default,omitzero"`
	Kind         string `json:"kind"`
	Title        string `json:"title,omitzero"`
	Bot          string `json:"bot,omitzero"`
	Machine      string `json:"machine,omitzero"`
	Runtime      Kind   `json:"runtime,omitzero"`
	Project      string `json:"project,omitzero"`
	Model        string `json:"model,omitzero"`
	Effort       string `json:"effort,omitzero"`
	WorkflowName string `json:"workflowName,omitzero"`
	Source       string `json:"source,omitzero"`
	Resume       string `json:"resume,omitzero"`
}

type ACPTarget struct {
	SessionID string          `json:"sessionId,omitzero"`
	Mode      InputMode       `json:"mode,omitzero"`
	Args      json.RawMessage `json:"args,omitzero"`
	Preview   bool            `json:"preview,omitzero"`
}

type ACPResult struct {
	Chat     *Chat     `json:"chat,omitzero"`
	Task     *Task     `json:"task,omitzero"`
	Workflow *Workflow `json:"workflow,omitzero"`
}

type ACPQuestion struct {
	WorkflowID string `json:"workflowId"`
	StepKey    string `json:"stepKey"`
}

type ACPAnswerResult struct {
	WorkflowID string `json:"workflowId"`
	StepKey    string `json:"stepKey"`
	Error      string `json:"error,omitzero"`
}

// ACPConfig describes whether a session config option overrides the target
// default, and records that default value.
type ACPConfig struct {
	Override bool   `json:"override,omitzero"`
	Default  string `json:"default,omitzero"`
}

func (q WorkflowQuestion) Form(id acp.SessionID) acp.CreateElicitationRequestFormSession {
	schema := acp.ElicitationSchema{
		Type:       acp.ElicitationSchemaTypeObject,
		Properties: map[string]acp.ElicitationPropertySchema{"text": acp.ElicitationPropertySchemaString{}},
		Required:   []string{"text"},
	}
	if len(q.Options) > 0 {
		schema.Properties["choice"] = acp.ElicitationPropertySchemaString{Enum: q.Options}
		schema.Required = []string{"choice"}
	}
	return acp.CreateElicitationRequestFormSession{SessionID: id, Message: q.Prompt, RequestedSchema: schema}
}
