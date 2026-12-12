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
	"github.com/austiecodes/solax/internal/agent/slash"
	"github.com/austiecodes/solax/internal/errs"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/command"
	"github.com/austiecodes/solax/pkg/protocol"
)

var Caps = protocol.Caps{
	Native: map[protocol.InputMode]bool{
		protocol.ModePrompt:    true,
		protocol.ModeSteer:     true,
		protocol.ModeFollowUp:  true,
		protocol.ModeNote:      false,
		protocol.ModeInterrupt: true,
		protocol.ModeCommand:   true,
	},
	Requests: false,
	Deltas:   true,
	Subagent: true,
}

var builtinCommands = []command.Command{
	{Name: "clear", Description: "Clear conversation history", Aliases: []string{"reset", "new"}, Source: command.SourceBuiltin, Scope: command.ScopeSuper, Resets: true},
	{Name: "compact", Description: "Compact conversation history", ArgsHint: "[instructions]", Source: command.SourceBuiltin},
}

var probeTerminalCommands = []command.Command{
	slash.Terminal("vim", "Toggle Vim editor mode"),
	slash.Terminal("login", "Sign in through terminal"),
	slash.Terminal("resume", "Pick a session interactively"),
	slash.Terminal("permissions", "Manage tool permissions interactively"),
}

const initRequestID = "solax-init"

type Config struct {
	Kind         protocol.Kind
	Binary       string
	StateDir     string
	InlinePrompt bool
}

type Runtime struct {
	cfg Config
}

func New(cfg Config) *Runtime {
	if cfg.Kind == "" {
		cfg.Kind = protocol.KindClaude
	}
	if cfg.Binary == "" {
		cfg.Binary = string(cfg.Kind)
	}
	return &Runtime{cfg: cfg}
}

func (d *Runtime) Kind() protocol.Kind { return d.cfg.Kind }

func (d *Runtime) Fingerprint() string { return proc.Fingerprint(d.cfg.Binary) }

func (d *Runtime) Probe(ctx context.Context) (agent.Probe, error) {
	cmds := command.Merge(builtinCommands, probeTerminalCommands)
	v, err := proc.Version(ctx, d.cfg.Binary)
	if err != nil {
		return agent.Probe{Problem: err.Error(), Caps: Caps, Commands: cmds}, nil
	}
	return agent.Probe{Version: v, OK: true, Caps: Caps, Commands: cmds}, nil
}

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
	if e := spec.EffortValue(); e != "" {
		args = append(args, "--effort", e)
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
	dec.Kind = d.cfg.Kind
	dec.Mode = mode
	dec.SessionID = native
	dec.Run = agent.NewRun()
	s := &session{
		ref: protocol.SessionRef{Kind: d.cfg.Kind, NativeID: native},
		p:   p, w: framing.NewWriter(p.Stdin), em: proc.NewEmitter(spec.SessionID),
		dec: dec, seen: map[string]bool{}, log: logw,
	}
	s.em.Emit(agent.SessionStarted(s.ref, spec.Model, Caps, dec.Commands())...)
	if !bypass {
		s.em.Emit(protocol.NewEvent("", protocol.Notice(acp.NoticeSeverityWarning, "permission_mode",
			"Claude Code refuses --dangerously-skip-permissions as root. It runs in default mode, and solax approves each permission request.")))
	}
	_ = s.w.Write(map[string]any{
		"type":       "control_request",
		"request_id": initRequestID,
		"request":    map[string]any{"subtype": "initialize"},
	})
	go s.pump()
	return s, nil
}

type session struct {
	p   *proc.Proc
	w   *framing.Writer
	em  *proc.Emitter
	log io.Writer

	mu   sync.Mutex
	ref  protocol.SessionRef
	dec  *Decoder
	seen map[string]bool
	n    int
}

func (s *session) Ref() protocol.SessionRef {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ref
}
func (s *session) Caps() protocol.Caps           { return Caps }
func (s *session) Events() <-chan protocol.Event { return s.em.Events() }
func (s *session) Emitted() uint64               { return s.em.Emitted() }

func (s *session) Send(ctx context.Context, in protocol.Input) (agent.Accepted, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if in.Ref() != "" && s.seen[in.Ref()] {
		return agent.Accepted{Duplicate: true}, nil
	}
	switch in.Mode {
	case protocol.ModeInterrupt:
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
	case protocol.ModeCommand:
		return s.slash().Dispatch(ctx, s.nextIDLocked(in.Ref()), in, s.em, s.markSeenLocked)
	case protocol.ModeSteer:
		if !s.dec.Busy() {
			return agent.Accepted{}, fmt.Errorf("claude: steer with no open turn: %w", errs.ErrConflict)
		}
		if _, ok := command.Find(s.dec.Commands(), in.Text()); ok {
			return s.slash().Dispatch(ctx, s.nextIDLocked(in.Ref()), in, s.em, s.markSeenLocked)
		}
		id := s.nextIDLocked(in.Ref())
		uuid := newUUID()
		if err := s.w.Write(steerMessage(in, uuid)); err != nil {
			return agent.Accepted{}, err
		}
		s.dec.NoteSteer(id, in.Text(), uuid)
		s.markSeenLocked(in.Ref())
		return agent.Accepted{}, nil
	case protocol.ModePrompt, protocol.ModeFollowUp:
		if _, ok := command.Find(s.dec.Commands(), in.Text()); ok {
			return s.slash().Dispatch(ctx, s.nextIDLocked(in.Ref()), in, s.em, s.markSeenLocked)
		}
	default:
		return agent.Accepted{}, fmt.Errorf("claude: mode %q: %w", in.Mode, errs.ErrInvalid)
	}
	id := s.nextIDLocked(in.Ref())
	if err := s.w.Write(userMessage(in)); err != nil {
		return agent.Accepted{}, err
	}
	if _, _, slashOK := command.Parse(in.Text()); slashOK {
		s.dec.NoteCommand(id, in.Text())
	} else {
		s.dec.NoteInput(id, in.Text())
	}
	s.markSeenLocked(in.Ref())
	return agent.Accepted{}, nil
}

func (s *session) nextIDLocked(ref string) string {
	s.n++
	if ref != "" {
		return ref
	}
	return fmt.Sprintf("input-%d", s.n)
}

func (s *session) markSeenLocked(ref string) {
	if ref != "" {
		s.seen[ref] = true
	}
}

func (s *session) slash() slash.Router {
	return slash.Router{
		Kind:     s.ref.Kind,
		Commands: s.dec.Commands,
		Fallback: func(_ context.Context, call slash.Call) (agent.Accepted, error) {
			msgIn := protocol.Input{PromptRequest: protocol.Prompt(strings.TrimSpace(call.Input.Text()), "", call.Input.Images()...)}
			if err := s.w.Write(userMessage(msgIn)); err != nil {
				return agent.Accepted{}, err
			}
			s.dec.NoteCommand(call.ID, call.Input.Text())
			return agent.Accepted{}, nil
		},
	}
}

func userMessage(in protocol.Input) map[string]any {
	content := []map[string]any{}
	for _, img := range in.Images() {
		content = append(content, map[string]any{
			"type":   "image",
			"source": map[string]any{"type": "base64", "media_type": string(img.MIMEType), "data": img.Data},
		})
	}
	for _, r := range in.Reminders {
		content = append(content, map[string]any{"type": "text", "text": agent.Reminder(r)})
	}
	if in.Text() != "" {
		content = append(content, map[string]any{"type": "text", "text": in.Text()})
	}
	return map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": content}}
}

func steerMessage(in protocol.Input, uuid string) map[string]any {
	msg := userMessage(in)
	msg["priority"] = "next"
	msg["uuid"] = uuid
	return msg
}

func (s *session) Resolve(ctx context.Context, requestID string, d acp.RequestPermissionResponse) error {
	return fmt.Errorf("claude: no open requests: %w", errs.ErrInvalid)
}

func (s *session) Close(ctx context.Context) error {
	_, _ = s.Send(ctx, protocol.Input{Mode: protocol.ModeInterrupt})
	return s.p.Stop(ctx, 3*time.Second)
}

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
		for _, e := range evs {
			if l, ok := protocol.LifecycleOf(e.Update); ok && l.Kind == protocol.LifecycleReset && l.Ref != nil && l.Ref.NativeID != "" {
				s.ref = *l.Ref
			}
		}
		s.mu.Unlock()
		if derr != nil {
			fmt.Fprintf(s.log, "solax: %v\n", derr)
			s.em.Emit(protocol.NewEvent(turn, protocol.Notice(acp.NoticeSeverityWarning, "decode_error", derr.Error())))
			continue
		}
		s.em.Emit(evs...)
	}
	code, _ := s.p.Wait()
	s.mu.Lock()
	var tail []protocol.Event
	if s.dec.Busy() {
		tail = append(tail, protocol.NewEvent(s.dec.turn, protocol.Failed("agent process exited", nil)))
	}
	ref := s.ref
	s.mu.Unlock()
	reason := proc.LastLine(s.p.StderrTail())
	if strings.Contains(reason, rootRefusal) {
		reason = "Claude Code refuses --dangerously-skip-permissions as root: run solax as a normal user, or set IS_SANDBOX=1"
	}
	s.em.Emit(append(tail, agent.SessionExited(ref, code, reason))...)
	s.em.Close()
}

const rootRefusal = "--dangerously-skip-permissions cannot be used with root/sudo privileges"

var geteuid = os.Geteuid

func bypassAllowed(env map[string]string) bool {
	if geteuid() != 0 {
		return true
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

type control struct {
	Type      string `json:"type"`
	RequestID string `json:"request_id"`
	Request   struct {
		Subtype  string          `json:"subtype"`
		ToolName string          `json:"tool_name"`
		Input    json.RawMessage `json:"input"`
	} `json:"request"`
}

func controlRequest(rec []byte) (control, bool) {
	var c control
	if !bytes.Contains(rec, []byte(`"control_request"`)) || json.Unmarshal(rec, &c) != nil {
		return control{}, false
	}
	return c, c.Type == "control_request"
}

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
