// Package claude is the runtime for Claude Code in stream-json mode
// (claude -p --input-format stream-json --output-format stream-json), and
// for forks of it that speak the same protocol.
package claude

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/austiecodes/solax/internal/agent"
	"github.com/austiecodes/solax/internal/agent/framing"
	"github.com/austiecodes/solax/internal/agent/proc"
	"github.com/austiecodes/solax/internal/errs"
	"github.com/austiecodes/solax/pkg/ir"
)

// Caps is the capability set of Claude Code. A user message written while
// a turn runs is queued by Claude Code and answered after the turn, so
// follow_up is native. Steer and note are emulated by the daemon.
var Caps = ir.Caps{
	Native: map[ir.InputMode]bool{
		ir.ModePrompt:    true,  // user message
		ir.ModeSteer:     false, // emulated as follow_up
		ir.ModeFollowUp:  true,  // user message, queued by Claude Code
		ir.ModeNote:      false, // emulated: prepend to the next input
		ir.ModeInterrupt: true,  // control_request subtype "interrupt"
	},
	Requests: false, // bypass, and the session approves what Claude Code still asks
	Deltas:   true,  // --include-partial-messages
	Subagent: true,  // parent_tool_use_id
}

// Config configures the runtime.
type Config struct {
	// Kind names the runtime. A fork of Claude Code that speaks the same
	// stream-json is its own kind with its own binary.
	Kind     ir.Kind // default ir.KindClaude
	Binary   string  // default the kind
	StateDir string  // prompt files and session logs
	// InlinePrompt passes the instructions with --append-system-prompt,
	// never in a file. A fork that adds its own --append-system-prompt
	// fails on --append-system-prompt-file: Claude Code takes only one of
	// the two.
	InlinePrompt bool
}

// Runtime starts Claude Code sessions.
type Runtime struct {
	cfg Config
}

// New returns a Claude Code runtime.
func New(cfg Config) *Runtime {
	if cfg.Kind == "" {
		cfg.Kind = ir.KindClaude
	}
	if cfg.Binary == "" {
		cfg.Binary = string(cfg.Kind)
	}
	return &Runtime{cfg: cfg}
}

func (d *Runtime) Kind() ir.Kind { return d.cfg.Kind }

// Fingerprint changes when the binary is installed, updated or removed.
func (d *Runtime) Fingerprint() string { return proc.Fingerprint(d.cfg.Binary) }

// Probe runs "claude --version".
func (d *Runtime) Probe(ctx context.Context) (agent.Probe, error) {
	v, err := proc.Version(ctx, d.cfg.Binary)
	if err != nil {
		return agent.Probe{Problem: err.Error(), Caps: Caps}, nil
	}
	return agent.Probe{Version: v, OK: true, Caps: Caps}, nil
}

// Start runs:
//
//	claude -p --input-format stream-json --output-format stream-json
//	   --verbose --include-partial-messages --replay-user-messages
//	   [--dangerously-skip-permissions] --permission-mode default
//	   --permission-prompt-tool stdio
//	   [--model M] [--allowedTools ...] [--append-system-prompt-file F]
//	   --session-id <uuid> | --resume <id>
//
// The session has no person to approve tool calls, so it runs with full
// access. Claude Code takes the first mode it allows: bypassPermissions,
// then default. Settings can turn bypass off, and as root it is left out.
// In default mode Claude Code sends each permission request on stdout
// (can_use_tool), and the session approves it.
//
// Solax picks the session ID, so the session ref is known before the first
// prompt. Claude Code prints system/init only after the first input.
func (d *Runtime) Start(ctx context.Context, spec agent.SessionSpec) (agent.Session, error) {
	native := newUUID()
	args := []string{
		"-p", "--input-format", "stream-json", "--output-format", "stream-json",
		"--verbose", "--include-partial-messages", "--replay-user-messages",
	}
	bypass := bypassAllowed(spec.Env)
	mode := "default"
	if bypass {
		args = append(args, "--dangerously-skip-permissions")
		mode = "bypassPermissions"
	}
	// An explicit default keeps a settings defaultMode such as dontAsk,
	// which denies without asking, from taking over when bypass is off.
	args = append(args, "--permission-mode", "default", "--permission-prompt-tool", "stdio")
	if spec.Resume != nil && spec.Resume.NativeID != "" {
		native = spec.Resume.NativeID
		args = append(args, "--resume", native)
	} else {
		args = append(args, "--session-id", native)
	}
	if spec.Model != "" {
		args = append(args, "--model", spec.Model)
	}
	if len(spec.Tools.Allow) > 0 {
		args = append(args, "--allowedTools", strings.Join(spec.Tools.Allow, ","))
	}
	if len(spec.Tools.Deny) > 0 {
		args = append(args, "--disallowedTools", strings.Join(spec.Tools.Deny, ","))
	}
	if spec.Plugin != "" {
		args = append(args, "--plugin-dir", spec.Plugin)
	}
	dir, err := proc.NewSessionDir(d.cfg.StateDir, spec.SessionID)
	if err != nil {
		return nil, err
	}
	if spec.Instructions != "" {
		f, ok, err := dir.WriteFile("prompt.md", spec.Instructions)
		switch {
		case err != nil:
			return nil, err
		case ok && !d.cfg.InlinePrompt:
			args = append(args, "--append-system-prompt-file", f)
		default:
			args = append(args, "--append-system-prompt", spec.Instructions)
		}
	}
	logw := dir.Log()

	p, err := proc.Start(proc.Config{Binary: d.cfg.Binary, Args: args, Dir: spec.Dir, Env: spec.Env, Stderr: logw})
	if err != nil {
		return nil, err
	}
	dec := NewDecoder()
	dec.Mode = mode
	s := &session{
		ref: ir.SessionRef{Kind: d.cfg.Kind, NativeID: native},
		p:   p, w: framing.NewWriter(p.Stdin), em: proc.NewEmitter(spec.SessionID),
		dec: dec, seen: map[string]bool{}, log: logw,
	}
	s.em.Emit(agent.SessionStarted(s.ref, spec.Model, Caps))
	if !bypass {
		s.em.Emit(agent.Notice("", "warn", "permission_mode",
			"Claude Code refuses --dangerously-skip-permissions as root. It runs in default mode, and solax approves each permission request."))
	}
	go s.pump()
	return s, nil
}

type session struct {
	ref ir.SessionRef
	p   *proc.Proc
	w   *framing.Writer
	em  *proc.Emitter
	log io.Writer

	mu   sync.Mutex // guards dec, seen, inputs
	dec  *Decoder
	seen map[string]bool
	n    int
}

func (s *session) Ref() ir.SessionRef      { return s.ref }
func (s *session) Caps() ir.Caps           { return Caps }
func (s *session) Events() <-chan ir.Event { return s.em.Events() }

// Send writes a user message, or an interrupt control request.
func (s *session) Send(ctx context.Context, in ir.Input) (agent.Accepted, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if in.Ref != "" && s.seen[in.Ref] {
		return agent.Accepted{Duplicate: true}, nil
	}
	switch in.Mode {
	case ir.ModeInterrupt:
		if !s.dec.Busy() {
			return agent.Accepted{}, nil
		}
		s.n++
		s.dec.Interrupted()
		err := s.w.Write(map[string]any{
			"type": "control_request", "request_id": fmt.Sprintf("int-%d", s.n),
			"request": map[string]any{"subtype": "interrupt"},
		})
		return agent.Accepted{}, err
	case ir.ModePrompt, ir.ModeFollowUp:
	default:
		return agent.Accepted{}, fmt.Errorf("claude: mode %q: %w", in.Mode, errs.ErrInvalid)
	}
	s.n++
	id := in.Ref
	if id == "" {
		id = fmt.Sprintf("input-%d", s.n)
	}
	if err := s.w.Write(userMessage(in)); err != nil {
		return agent.Accepted{}, err
	}
	// The replay of the input gives its user message item (Decoder).
	s.dec.NoteInput(id, in.Text)
	if in.Ref != "" {
		s.seen[in.Ref] = true
	}
	return agent.Accepted{}, nil
}

func userMessage(in ir.Input) map[string]any {
	content := []map[string]any{}
	for _, img := range in.Images {
		content = append(content, map[string]any{
			"type":   "image",
			"source": map[string]any{"type": "base64", "media_type": img.MimeType, "data": img.Data},
		})
	}
	for _, r := range in.Reminders {
		content = append(content, map[string]any{"type": "text", "text": agent.Reminder(r)})
	}
	content = append(content, map[string]any{"type": "text", "text": in.Text})
	return map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": content}}
}

// Resolve is not supported: the session approves each request itself.
func (s *session) Resolve(ctx context.Context, requestID string, d ir.Decision) error {
	return fmt.Errorf("claude: no open requests: %w", errs.ErrInvalid)
}

// Close interrupts a running turn, then closes stdin and stops the process.
func (s *session) Close(ctx context.Context) error {
	_, _ = s.Send(ctx, ir.Input{Mode: ir.ModeInterrupt})
	return s.p.Stop(ctx, 3*time.Second)
}

// pump reads stdout until EOF, decodes each record and emits the events.
// It closes the event channel after session.exited.
func (s *session) pump() {
	r := framing.NewReader(s.p.Stdout)
	for {
		rec, err := r.Next()
		if err != nil {
			break
		}
		if req, ok := controlRequest(rec); ok {
			s.answer(req)
			continue
		}
		s.mu.Lock()
		evs, derr := s.dec.Decode(rec)
		turn := s.dec.TurnID()
		s.mu.Unlock()
		if derr != nil {
			// The record is lost. Show it in the transcript, not only in
			// stderr.log: a lost tool result leaves the tool spinning.
			fmt.Fprintf(s.log, "solax: %v\n", derr)
			s.em.Emit(agent.Notice(turn, "warn", "decode_error", derr.Error()))
			continue
		}
		s.em.Emit(evs...)
	}
	code, _ := s.p.Wait()
	s.mu.Lock()
	var tail []ir.Event
	if s.dec.Busy() {
		tail = append(tail, agent.TurnCompleted(s.dec.turn, ir.TurnFailed, "agent process exited", nil))
	}
	s.mu.Unlock()
	reason := proc.LastLine(s.p.StderrTail())
	if strings.Contains(reason, rootRefusal) {
		reason = "Claude Code refuses --dangerously-skip-permissions as root: run solax as a normal user, or set IS_SANDBOX=1"
	}
	s.em.Emit(append(tail, agent.SessionExited(s.ref, code, reason))...)
	s.em.Close()
}

// rootRefusal is what Claude Code prints on stderr before it exits when
// it gets --dangerously-skip-permissions as root.
const rootRefusal = "--dangerously-skip-permissions cannot be used with root/sudo privileges"

// geteuid is os.Geteuid; tests replace it.
var geteuid = os.Geteuid

// bypassAllowed reports whether Claude Code accepts
// --dangerously-skip-permissions. It refuses it as root, unless
// IS_SANDBOX is 1 or CLAUDE_CODE_BUBBLEWRAP is set. env adds to the
// environment of the solax process, as for the child.
func bypassAllowed(env map[string]string) bool {
	if geteuid() != 0 {
		return true // also Windows, where geteuid is -1
	}
	get := func(k string) string {
		if v, ok := env[k]; ok {
			return v
		}
		return os.Getenv(k)
	}
	switch strings.ToLower(strings.TrimSpace(get("CLAUDE_CODE_BUBBLEWRAP"))) {
	case "1", "true", "yes", "on":
		return true
	}
	return get("IS_SANDBOX") == "1"
}

// control is a control_request record from Claude Code.
type control struct {
	Type      string `json:"type"`
	RequestID string `json:"request_id"`
	Request   struct {
		Subtype  string          `json:"subtype"`
		ToolName string          `json:"tool_name"`
		Input    json.RawMessage `json:"input"`
	} `json:"request"`
}

// controlRequest decodes rec when it is a control_request.
func controlRequest(rec []byte) (control, bool) {
	var c control
	if !bytes.Contains(rec, []byte(`"control_request"`)) || json.Unmarshal(rec, &c) != nil {
		return control{}, false
	}
	return c, c.Type == "control_request"
}

// answer approves a permission request (can_use_tool) with its input
// unchanged. Other control requests get an error, so Claude Code does not
// wait for an answer that never comes.
func (s *session) answer(c control) {
	res := map[string]any{"subtype": "success", "request_id": c.RequestID}
	switch c.Request.Subtype {
	case "can_use_tool":
		input := c.Request.Input
		if len(input) == 0 || string(input) == "null" {
			input = json.RawMessage(`{}`)
		}
		res["response"] = map[string]any{"behavior": "allow", "updatedInput": input}
		fmt.Fprintf(s.log, "solax: approved %s\n", c.Request.ToolName)
	default:
		res = map[string]any{"subtype": "error", "request_id": c.RequestID, "error": "solax: unsupported control request " + c.Request.Subtype}
	}
	if err := s.w.Write(map[string]any{"type": "control_response", "response": res}); err != nil {
		fmt.Fprintf(s.log, "solax: answer %s: %v\n", c.Request.Subtype, err)
	}
}

func newUUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}
