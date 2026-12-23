package protocol

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
)

type Machine struct {
	ID       string         `json:"id"`
	Name     string         `json:"name"`
	State    MachineState   `json:"state"`
	Online   bool           `json:"online"`
	LastSeen time.Time      `json:"last_seen"`
	Runtimes []RuntimeProbe `json:"runtimes"`
}

type MachineState string

const (
	MachinePending  MachineState = "pending"
	MachineApproved MachineState = "approved"
	MachineRevoked  MachineState = "revoked"
)

type MachineEnrollment struct {
	Name      string `json:"name"`
	TokenHash string `json:"token_hash"`
}

type MachineEnrolled struct {
	MachineID string       `json:"machine_id"`
	State     MachineState `json:"state"`
	PairCode  string       `json:"pair_code,omitempty"`
	PairUntil time.Time    `json:"pair_until,omitzero"`
}

type ApproveMachineRequest struct {
	Code string `json:"code"`
}

type DirectoryRequest struct {
	Path         string `json:"path"`
	Filter       string `json:"filter,omitempty"`
	IncludeFiles bool   `json:"include_files,omitempty"`
	Limit        int    `json:"limit,omitempty"`
	Offset       int    `json:"offset,omitempty"`
}

type DirectoryEntry struct {
	Name             string    `json:"name"`
	IsDirectory      bool      `json:"is_directory"`
	Size             int64     `json:"size"`
	ModificationTime time.Time `json:"modification_time"`
}

type DirectoryList struct {
	Names     []string         `json:"names"`
	Entries   []DirectoryEntry `json:"entries"`
	HasMore   bool             `json:"has_more"`
	Truncated bool             `json:"truncated"`
}

type FileReadRequest struct {
	Machine string `json:"machine"`
	Path    string `json:"path"`
	Offset  int64  `json:"offset,omitempty"`
	Length  int64  `json:"length,omitempty"`
}

type FileReadResult struct {
	AbsolutePath     string    `json:"absolute_path"`
	Size             int64     `json:"size"`
	ModificationTime time.Time `json:"modification_time"`
	Permissions      string    `json:"permissions"`
	Kind             string    `json:"kind"`
	MimeType         string    `json:"mime_type"`
	Content          string    `json:"content,omitempty"`
	NextOffset       int64     `json:"next_offset"`
	Truncated        bool      `json:"truncated"`
	TooLarge         bool      `json:"too_large"`
}

type GitStatusRequest struct {
	Path string `json:"path"`
}

type GitFileChange struct {
	Path      string `json:"path"`
	OldPath   string `json:"old_path,omitempty"`
	Status    string `json:"status"`
	Staged    bool   `json:"staged"`
	Additions int    `json:"additions,omitempty"`
	Deletions int    `json:"deletions,omitempty"`
	Binary    bool   `json:"binary,omitempty"`
}

type GitStatusResult struct {
	IsRepo    bool            `json:"is_repo"`
	Root      string          `json:"root,omitempty"`
	Prefix    string          `json:"prefix,omitempty"`
	Branch    string          `json:"branch,omitempty"`
	Ahead     int             `json:"ahead,omitempty"`
	Behind    int             `json:"behind,omitempty"`
	Changes   []GitFileChange `json:"changes,omitempty"`
	Truncated bool            `json:"truncated,omitempty"`
}

type GitDiffRequest struct {
	Path   string `json:"path"`
	File   string `json:"file,omitempty"`
	Staged bool   `json:"staged,omitempty"`
}

type GitDiffResult struct {
	Root      string `json:"root,omitempty"`
	File      string `json:"file,omitempty"`
	Staged    bool   `json:"staged,omitempty"`
	Status    string `json:"status,omitempty"`
	Binary    bool   `json:"binary,omitempty"`
	Truncated bool   `json:"truncated,omitempty"`
	Additions int    `json:"additions,omitempty"`
	Deletions int    `json:"deletions,omitempty"`
	Diff      string `json:"diff,omitempty"`
}

type TargetKind string

const (
	TargetDirect TargetKind = "direct"
	TargetBot    TargetKind = "bot"
)

type Bot struct {
	ID            string         `json:"id"`
	Name          string         `json:"name"`
	Description   string         `json:"description"`
	Instructions  string         `json:"instructions,omitempty"`
	MachineID     string         `json:"machine_id"`
	Machine       string         `json:"machine"`
	Online        bool           `json:"online"`
	Runtime       Kind           `json:"runtime"`
	Model         string         `json:"model,omitempty"`
	Effort        string         `json:"effort,omitempty"`
	Options       map[string]any `json:"options,omitempty"`
	MaxConcurrent int            `json:"max_concurrent"`
	SessionID     string         `json:"session_id,omitempty"`
}

type CreateBotRequest struct {
	Machine       string         `json:"machine"`
	Name          string         `json:"name"`
	Description   string         `json:"description"`
	Instructions  string         `json:"instructions,omitempty"`
	Runtime       Kind           `json:"runtime"`
	Model         string         `json:"model,omitempty"`
	Effort        string         `json:"effort,omitempty"`
	Options       map[string]any `json:"options,omitempty"`
	MaxConcurrent int            `json:"max_concurrent,omitempty"`
}

type UpdateBotRequest struct {
	Description   *string        `json:"description,omitempty"`
	Instructions  *string        `json:"instructions,omitempty"`
	Model         *string        `json:"model,omitempty"`
	Effort        *string        `json:"effort,omitempty"`
	Options       map[string]any `json:"options,omitempty"`
	MaxConcurrent *int           `json:"max_concurrent,omitempty"`
}

type TaskState string

const (
	TaskQueued    TaskState = "queued"
	TaskRunning   TaskState = "running"
	TaskDone      TaskState = "done"
	TaskFailed    TaskState = "failed"
	TaskCancelled TaskState = "cancelled"
)

func (s TaskState) Active() bool   { return s == TaskQueued || s == TaskRunning }
func (s TaskState) Terminal() bool { return s == TaskDone || s == TaskFailed || s == TaskCancelled }

type Task struct {
	ID              string     `json:"id"`
	Number          int        `json:"number,omitempty"`
	TargetKind      TargetKind `json:"target_kind"`
	Bot             string     `json:"bot,omitempty"`
	BotID           string     `json:"bot_id,omitempty"`
	MachineID       string     `json:"machine_id"`
	Machine         string     `json:"machine,omitempty"`
	Runtime         Kind       `json:"runtime"`
	Project         string     `json:"project,omitempty"`
	ProjectID       string     `json:"project_id,omitempty"`
	SessionID       string     `json:"session_id"`
	RequestedBy     string     `json:"requested_by"`
	TurnBy          string     `json:"turn_by"`
	WorkflowID      string     `json:"workflow_id,omitempty"`
	ChatID          string     `json:"chat_id,omitempty"`
	ParentSessionID string     `json:"parent_session_id,omitempty"`
	Title           string     `json:"title"`
	Prompt          string     `json:"prompt"`
	State           TaskState  `json:"state"`
	Result          string     `json:"result,omitempty"`
	Error           string     `json:"error,omitempty"`
	CreatedAt       time.Time  `json:"created_at"`
	UpdatedAt       time.Time  `json:"updated_at"`
}

// TargetLabel returns the display name of the task target: the bot name for
// bot tasks, or the runtime kind for direct runtime tasks.
func (j Task) TargetLabel() string {
	if j.TargetKind == TargetBot && j.Bot != "" {
		return j.Bot
	}
	if j.Runtime != "" {
		return string(j.Runtime)
	}
	return j.Bot
}

func TaskCode(number int, fallback string) string {
	if number > 0 {
		return fmt.Sprintf("T-%d", number)
	}
	return fallback
}

func (j Task) Code() string { return TaskCode(j.Number, j.ID) }

// Label puts the task number before text. It returns text for an unnumbered task.
func (j Task) Label(text string) string {
	if j.Number <= 0 {
		return text
	}
	if text == "" {
		return j.Code()
	}
	return j.Code() + " · " + text
}

func ParseTaskNumber(ref string) (int, bool) {
	s := strings.TrimSpace(ref)
	if s == "" {
		return 0, false
	}
	switch {
	case strings.HasPrefix(s, "T-") || strings.HasPrefix(s, "t-"):
		s = s[2:]
	case strings.HasPrefix(s, "#"):
		s = s[1:]
	}
	if s == "" {
		return 0, false
	}
	for i := range len(s) {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
	}
	n, err := strconv.Atoi(s)
	if err != nil || n <= 0 {
		return 0, false
	}
	return n, true
}

type DispatchRequest struct {
	Bot     string `json:"bot,omitempty"`
	Machine string `json:"machine,omitempty"`
	Runtime Kind   `json:"runtime,omitempty"`
	Project string `json:"project,omitempty"`
	Prompt  string `json:"prompt"`
}

type Project struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Kind        string `json:"kind"`
	MachineID   string `json:"machine_id,omitempty"`
	Machine     string `json:"machine,omitempty"`
	Path        string `json:"path,omitempty"`
	Online      bool   `json:"online"`
}

type CreateProjectRequest struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Kind        string `json:"kind,omitempty"`
	Machine     string `json:"machine"`
	Path        string `json:"path"`
}

type UpdateProjectRequest struct {
	Name        *string `json:"name,omitempty"`
	Description *string `json:"description,omitempty"`
	Path        *string `json:"path,omitempty"`
}

type PendingInputState string

const (
	InputQueued   PendingInputState = "queued"
	InputSteering PendingInputState = "steering"
)

type PendingInput struct {
	ID        string            `json:"id"`
	SessionID string            `json:"session_id"`
	Mode      InputMode         `json:"mode"`
	State     PendingInputState `json:"state"`
	Author    string            `json:"author,omitempty"`
	MessageID string            `json:"message_id,omitempty"`
	Text      string            `json:"text"`
	CreatedAt time.Time         `json:"created_at"`
}

type SessionInputsNote struct {
	SessionID string         `json:"session_id"`
	TaskID    string         `json:"task_id,omitempty"`
	Super     bool           `json:"super,omitempty"`
	Inputs    []PendingInput `json:"inputs"`
}

type Push struct {
	Event   string          `json:"event"`
	Payload json.RawMessage `json:"payload,omitempty"`
}

type Chat struct {
	ID        string    `json:"id"`
	SessionID string    `json:"session_id"`
	Title     string    `json:"title"`
	Busy      bool      `json:"busy"`
	Queued    bool      `json:"queued,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type Object struct {
	ID      string            `json:"id"`
	Type    string            `json:"type"`
	Summary string            `json:"summary"`
	Links   map[string]string `json:"links,omitempty"`
}

type ErrorResponse struct {
	Error string `json:"error"`
}

type WorkflowMeta struct {
	Name        string          `json:"name,omitempty"`
	Description string          `json:"description,omitempty"`
	WhenToUse   string          `json:"whenToUse,omitempty"`
	Phases      []WorkflowPhase `json:"phases,omitempty"`
}

type WorkflowPhase struct {
	Title  string `json:"title"`
	Detail string `json:"detail,omitempty"`
}

type WorkflowState string

const (
	WorkflowPending   WorkflowState = "pending"
	WorkflowRunning   WorkflowState = "running"
	WorkflowWaiting   WorkflowState = "waiting"
	WorkflowDone      WorkflowState = "done"
	WorkflowFailed    WorkflowState = "failed"
	WorkflowCancelled WorkflowState = "cancelled"
)

func (s WorkflowState) Active() bool { return s == WorkflowRunning || s == WorkflowWaiting }
func (s WorkflowState) Terminal() bool {
	return s == WorkflowDone || s == WorkflowFailed || s == WorkflowCancelled
}

type Workflow struct {
	ID              string          `json:"id"`
	ChatID          string          `json:"chat_id,omitempty"`
	ParentSessionID string          `json:"parent_session_id,omitempty"`
	Name            string          `json:"name,omitempty"`
	Title           string          `json:"title"`
	RequestedBy     string          `json:"requested_by"`
	ResumeFrom      string          `json:"resume_from,omitempty"`
	State           WorkflowState   `json:"state"`
	Result          json.RawMessage `json:"result,omitempty"`
	Error           string          `json:"error,omitempty"`
	Logs            string          `json:"logs,omitempty"`
	Source          string          `json:"source,omitempty"`
	Args            json.RawMessage `json:"args,omitempty"`
	Meta            WorkflowMeta    `json:"meta,omitzero"`
	Steps           []WorkflowStep  `json:"steps,omitempty"`
	CreatedAt       time.Time       `json:"created_at"`
	UpdatedAt       time.Time       `json:"updated_at"`
}

type StepState string

const (
	StepPending StepState = "pending"
	StepDone    StepState = "done"
	StepFailed  StepState = "failed"
)

type WorkflowStep struct {
	Key       string            `json:"key"`
	Seq       int               `json:"seq"`
	Kind      string            `json:"kind"`
	Target    string            `json:"target,omitempty"`
	Question  *WorkflowQuestion `json:"question,omitempty"`
	Phase     string            `json:"phase,omitempty"`
	Label     string            `json:"label,omitempty"`
	Loop      string            `json:"loop,omitempty"`
	Round     int               `json:"round,omitempty"`
	MaxRounds int               `json:"max_rounds,omitempty"`
	State     StepState         `json:"state"`
	Output    json.RawMessage   `json:"output,omitempty"`
	CreatedAt time.Time         `json:"created_at"`
	UpdatedAt time.Time         `json:"updated_at"`
}

type WorkflowQuestion struct {
	Prompt  string   `json:"prompt"`
	Options []string `json:"options,omitempty"`
}

type SavedWorkflow struct {
	Name        string       `json:"name"`
	Description string       `json:"description"`
	Meta        WorkflowMeta `json:"meta"`
	Source      string       `json:"source,omitempty"`
	UpdatedAt   time.Time    `json:"updated_at"`
}

type WorkflowList struct {
	Saved []SavedWorkflow `json:"saved"`
	Runs  []Workflow      `json:"runs"`
}

type WorkflowItem struct {
	Run   *Workflow      `json:"run,omitempty"`
	Saved *SavedWorkflow `json:"saved,omitempty"`
	Runs  []Workflow     `json:"runs,omitempty"`
}

type StartWorkflowRequest struct {
	Source  string          `json:"source,omitempty"`
	Name    string          `json:"name,omitempty"`
	Args    json.RawMessage `json:"args,omitempty"`
	Resume  string          `json:"resume,omitempty"`
	Preview bool            `json:"preview,omitempty"`
}

type ApproveWorkflowRequest struct {
	Args json.RawMessage `json:"args,omitempty"`
}

type SaveWorkflowRequest struct {
	Source string `json:"source"`
}

type AnswerRequest struct {
	StepKey string `json:"step_key"`
	Choice  string `json:"choice,omitempty"`
	Text    string `json:"text,omitempty"`
}
