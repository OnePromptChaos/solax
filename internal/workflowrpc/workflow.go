package workflowrpc

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"time"

	"github.com/austiecodes/solax/pkg/protocol"
)

const (
	Command     = "workflow-runner"
	Version     = 2
	MaxSteps    = 200
	MaxTasks    = 8
	WorkflowKey = "solax.dev/workflow"
	StepKey     = "solax.dev/step"
	LogKey      = "solax.dev/log"
	ResultKey   = "solax.dev/result"
	OrderKey    = "solax.dev/order"

	Dispatch = "_solax/dispatch"
	Reply    = "_solax/reply"
	Bots     = "_solax/bots"
	Recall   = "_solax/recall"
	Await    = "_solax/await"
	Sleep    = "_solax/sleep"
)

var Methods = []string{Dispatch, Reply, Bots, Recall, Await, Sleep}

type Capabilities struct {
	Version int      `json:"version"`
	Methods []string `json:"methods,omitzero"`
}

type Program struct {
	RunID    string          `json:"runId,omitzero"`
	Source   string          `json:"source"`
	Args     json.RawMessage `json:"args"`
	Deadline time.Time       `json:"deadline"`
}

type Log struct {
	Seq       int    `json:"seq"`
	Text      string `json:"text"`
	Phase     string `json:"phase,omitzero"`
	Loop      string `json:"loop,omitzero"`
	Round     int    `json:"round,omitzero"`
	MaxRounds int    `json:"maxRounds,omitzero"`
}

type Step struct {
	Key       string `json:"stepKey"`
	Seq       int    `json:"seq"`
	Phase     string `json:"phase,omitzero"`
	Label     string `json:"label,omitzero"`
	Loop      string `json:"loop,omitzero"`
	Round     int    `json:"round,omitzero"`
	MaxRounds int    `json:"maxRounds,omitzero"`
}

func Fingerprint(kind, ident string) string {
	sum := sha256.Sum256([]byte(kind + "\x00" + ident))
	return hex.EncodeToString(sum[:])
}

type DispatchRequest struct {
	Step
	SessionID string          `json:"sessionId"`
	Bot       string          `json:"bot,omitzero"`
	Machine   string          `json:"machine,omitzero"`
	Runtime   protocol.Kind   `json:"runtime,omitzero"`
	Project   string          `json:"project,omitzero"`
	Prompt    string          `json:"prompt"`
	Schema    json.RawMessage `json:"schema,omitzero"`
}

type ReplyRequest struct {
	Step
	SessionID string          `json:"sessionId"`
	TaskID    string          `json:"taskId"`
	Text      string          `json:"text"`
	Schema    json.RawMessage `json:"schema,omitzero"`
}

type Receipt struct {
	TaskID        string `json:"taskId"`
	TaskSessionID string `json:"taskSessionId"`
}

type AwaitRequest struct {
	SessionID string `json:"sessionId"`
	StepKey   string `json:"stepKey"`
}

type AwaitResult struct {
	Outcome TaskOutcome `json:"outcome"`
	Order   int64       `json:"order"`
}

type TaskOutcome struct {
	ID         string              `json:"id"`
	SessionID  string              `json:"sessionId"`
	TargetKind protocol.TargetKind `json:"targetKind"`
	Bot        string              `json:"bot"`
	Runtime    protocol.Kind       `json:"runtime"`
	Project    string              `json:"project"`
	State      protocol.TaskState  `json:"state"`
	Result     string              `json:"result"`
	Data       json.RawMessage     `json:"data,omitzero"`
	Error      string              `json:"error,omitempty"`
}

type BotsRequest struct {
	Step
	SessionID string `json:"sessionId"`
}

type BotsResult struct {
	Bots  []BotInfo `json:"bots"`
	Order int64     `json:"order"`
}

type BotInfo struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	MachineID   string `json:"machineId"`
	Machine     string `json:"machine"`
	Runtime     string `json:"runtime"`
	Online      bool   `json:"online"`
	Description string `json:"description"`
}

type RecallRequest struct {
	Step
	SessionID string `json:"sessionId"`
	Type      string `json:"type"`
	ID        string `json:"id"`
}

type RecallResult struct {
	Object protocol.Object `json:"object"`
	Order  int64           `json:"order"`
}

type SleepRequest struct {
	Step
	SessionID string  `json:"sessionId"`
	MS        float64 `json:"ms"`
}

type SleepResult struct {
	Order int64 `json:"order"`
}

type Failure struct {
	Order int64 `json:"order"`
}
