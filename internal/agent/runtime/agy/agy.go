package agy

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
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
		protocol.ModeSteer:     false,
		protocol.ModeFollowUp:  false,
		protocol.ModeNote:      false,
		protocol.ModeInterrupt: true,
		protocol.ModeCommand:   true,
	},
}

var builtinCommands = []command.Command{
	{Name: "clear", Description: "Clear conversation history", Aliases: []string{"new", "reset"}, Source: command.SourceBuiltin, Scope: command.ScopeSuper, Resets: true},
	{Name: "compact", Description: "Compact conversation history", ArgsHint: "[instructions]", Source: command.SourceBuiltin},
	{Name: "goal", Description: "Run autonomously until the goal is complete", ArgsHint: "<objective>", Source: command.SourceBuiltin},
	{Name: "boost", Description: "Run multi-agent deep reasoning loops", ArgsHint: "<task>", Source: command.SourceBuiltin},
	{Name: "plan", Description: "Outline steps before writing code", ArgsHint: "[task]", Source: command.SourceBuiltin},
}

var terminalCommands = []command.Command{
	slash.Terminal("agents", "Open interactive Agent Manager panel"),
	slash.Terminal("config", "Open interactive Settings Editor"),
	slash.Terminal("settings", "Open interactive Settings Editor"),
	slash.Terminal("context", "Open interactive context panel"),
	slash.Terminal("credits", "View AI credits in terminal"),
	slash.Terminal("diff", "Inspect working tree diff in TUI"),
	slash.Terminal("exit", "Close TUI session"),
	slash.Terminal("quit", "Close TUI session"),
	slash.Terminal("hooks", "Browse hooks in TUI"),
	slash.Terminal("keybindings", "Open keyboard shortcut editor"),
	slash.Terminal("logout", "Sign out interactively"),
	slash.Terminal("mcp", "Open MCP server manager in TUI"),
	slash.Terminal("model", "Pick a model interactively"),
	slash.Terminal("permissions", "Manage tool permissions interactively"),
	slash.Terminal("resume", "Pick a conversation interactively"),
	slash.Terminal("usage", "Show account quota usage"),
	slash.Terminal("vim", "Toggle Vim editor mode"),
}

type Config struct {
	Binary           string
	StateDir         string
	Env              proc.Env
	TitleLookup      func(ctx context.Context, conversationID string) (string, error)
	TitleRetryDelays []time.Duration
}

var defaultTitleRetryDelays = []time.Duration{0, 2 * time.Second, 6 * time.Second}

type Runtime struct {
	cfg     Config
	catMu   sync.RWMutex
	catalog agyModelCatalog
}

func New(cfg Config) *Runtime {
	if cfg.Binary == "" {
		cfg.Binary = string(protocol.KindAgy)
	}
	return &Runtime{cfg: cfg}
}

func (d *Runtime) Kind() protocol.Kind { return protocol.KindAgy }

func (d *Runtime) Fingerprint() string { return proc.Fingerprint(d.cfg.Binary) }

func (d *Runtime) Probe(ctx context.Context) (agent.Probe, error) {
	cmds := command.Merge(builtinCommands, terminalCommands)
	v, err := d.cfg.Env.Version(ctx, d.cfg.Binary)
	if err != nil {
		return agent.Probe{Problem: err.Error(), Caps: Caps, Commands: cmds}, nil
	}
	cat := discoverModelCatalog(ctx, d.cfg.Binary, d.cfg.Env)
	d.catMu.Lock()
	d.catalog = cat
	d.catMu.Unlock()
	return agent.Probe{Version: v, OK: true, Caps: Caps, Commands: cmds, Models: cat.models}, nil
}

func (d *Runtime) modelCatalog() agyModelCatalog {
	d.catMu.RLock()
	defer d.catMu.RUnlock()
	return d.catalog
}

func (d *Runtime) Start(ctx context.Context, spec agent.SessionSpec) (agent.Session, error) {
	sdir, err := proc.NewSessionDir(d.cfg.StateDir, spec.SessionID)
	if err != nil {
		return nil, err
	}
	roleDir, tempDir, err := prepareRoleDir(sdir.Path, spec)
	if err != nil {
		return nil, err
	}
	logw := sdir.Log()
	resumeID := ""
	if spec.Resume != nil {
		resumeID = spec.Resume.NativeID
	}
	dec := NewDecoder()
	dec.SessionID = resumeID
	dec.Run = agent.NewRun()

	lookup := d.cfg.TitleLookup
	if lookup == nil {
		lookup = lookupConversationTitle
	}
	delays := d.cfg.TitleRetryDelays
	if len(delays) == 0 {
		delays = defaultTitleRetryDelays
	}

	cat := d.modelCatalog()
	s := &session{
		binary:           d.cfg.Binary,
		baseEnv:          d.cfg.Env,
		spec:             spec,
		catalog:          cat,
		roleDir:          roleDir,
		tempDir:          tempDir,
		em:               proc.NewEmitter(spec.SessionID),
		log:              logw,
		titleLookup:      lookup,
		titleRetryDelays: delays,
		ref:              protocol.SessionRef{Kind: protocol.KindAgy, NativeID: resumeID},
		dec:              dec,
		seen:             map[string]bool{},
	}
	dec.NormalizeModel = func(raw string) (string, string) {
		return cat.normalizeReported(raw, s.spec.Model)
	}
	s.mu.Lock()
	if err := s.spawnLocked(resumeID); err != nil {
		s.mu.Unlock()
		s.em.Close()
		s.cleanupTemp()
		return nil, err
	}
	s.em.Emit(agent.SessionStarted(s.ref, spec.Model, dec.Commands())...)
	if e := spec.EffortValue(); e != "" {
		s.em.Emit(protocol.NewEvent("", protocol.ConfigOptionUpdate(spec.Model, e)))
	}
	if resumeID != "" {
		s.startTitleLookupLocked(resumeID)
	}
	s.mu.Unlock()
	return s, nil
}

type session struct {
	binary           string
	baseEnv          proc.Env
	spec             agent.SessionSpec
	catalog          agyModelCatalog
	roleDir          string
	tempDir          string
	em               *proc.Emitter
	log              io.Writer
	titleLookup      func(ctx context.Context, conversationID string) (string, error)
	titleRetryDelays []time.Duration
	bgWG             sync.WaitGroup

	mu                  sync.Mutex
	p                   *proc.Proc
	w                   *framing.Writer
	gen                 int
	interruptSent       bool
	inputAfterInterrupt bool
	needsRespawn        bool
	closing             bool
	titleChecking       bool
	titleDone           bool
	titleGen            uint64
	titleCancel         context.CancelFunc
	ref                 protocol.SessionRef
	dec                 *Decoder
	seen                map[string]bool
	n                   int
}

func (s *session) Ref() protocol.SessionRef {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ref
}

func (s *session) Caps() protocol.Caps           { return Caps }
func (s *session) Events() <-chan protocol.Event { return s.em.Events() }
func (s *session) Emitted() uint64               { return s.em.Emitted() }

func (s *session) spawnLocked(resumeID string) error {
	args, err := buildArgsWithCatalog(s.spec, s.catalog, s.roleDir, resumeID)
	if err != nil {
		return err
	}
	p, err := proc.Start(proc.Config{
		Binary:  s.binary,
		Args:    args,
		Dir:     s.spec.Dir,
		BaseEnv: s.baseEnv,
		Env:     s.spec.Env,
		Stderr:  s.log,
	})
	if err != nil {
		return err
	}
	s.gen++
	gen := s.gen
	s.p = p
	s.interruptSent, s.inputAfterInterrupt = false, false
	s.w = framing.NewWriter(p.Stdin)
	go s.pump(gen, p)
	return nil
}

func buildArgs(spec agent.SessionSpec, roleDir, resumeID string) ([]string, error) {
	return buildArgsWithCatalog(spec, agyModelCatalog{}, roleDir, resumeID)
}

func buildArgsWithCatalog(spec agent.SessionSpec, cat agyModelCatalog, roleDir, resumeID string) ([]string, error) {
	settings := map[string]any{
		"artifactReviewPolicy": "always-proceed",
		"notifications":        false,
		"showTips":             false,
		"showFeedbackSurvey":   false,
	}
	if len(spec.Tools.Allow) > 0 || len(spec.Tools.Deny) > 0 {
		perms := map[string]any{}
		if len(spec.Tools.Allow) > 0 {
			perms["allow"] = spec.Tools.Allow
		}
		if len(spec.Tools.Deny) > 0 {
			perms["deny"] = spec.Tools.Deny
		}
		settings["permissions"] = perms
	}
	sb, err := json.Marshal(settings)
	if err != nil {
		return nil, err
	}
	args := []string{
		"--input-format", "stream-json",
		"--output-format", "stream-json",
		"--dangerously-skip-permissions",
		"--settings", string(sb),
	}
	if resumeID != "" {
		args = append(args, "--conversation", resumeID)
	}
	launchModel, launchEffort := cat.resolveLaunch(spec.Model, spec.EffortValue())
	if launchModel != "" {
		args = append(args, "--model", launchModel)
	}
	if launchEffort != "" {
		args = append(args, "--effort", launchEffort)
	}
	if roleDir != "" {
		args = append(args, "--add-dir", roleDir)
	}
	return args, nil
}

func (s *session) Send(ctx context.Context, in protocol.Input) (agent.Accepted, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closing {
		return agent.Accepted{}, fmt.Errorf("agy: session is closed: %w", errs.ErrUnavailable)
	}
	if len(in.Images()) > 0 {
		return agent.Accepted{}, fmt.Errorf("agy: image input is not supported: %w", errs.ErrInvalid)
	}
	if in.Ref() != "" && s.seen[in.Ref()] {
		return agent.Accepted{Duplicate: true}, nil
	}
	switch in.Mode {
	case protocol.ModeInterrupt:
		if !s.dec.Busy() || s.p == nil {
			return agent.Accepted{}, nil
		}
		s.dec.Interrupted()
		s.interruptSent, s.inputAfterInterrupt = true, false
		s.p.Signal(syscall.SIGINT)
		return agent.Accepted{}, nil
	case protocol.ModeCommand:
		return s.slash().Dispatch(ctx, s.nextIDLocked(in.Ref()), in, s.em, s.markSeenLocked)
	case protocol.ModePrompt:
		if _, ok := command.Find(s.dec.Commands(), in.Text()); ok {
			return s.slash().Dispatch(ctx, s.nextIDLocked(in.Ref()), in, s.em, s.markSeenLocked)
		}
	default:
		return agent.Accepted{}, fmt.Errorf("agy: mode %q: %w", in.Mode, errs.ErrInvalid)
	}
	if s.needsRespawn && !s.dec.Busy() && s.p != nil {
		s.recycleLocked(ctx)
	}
	if s.p == nil {
		if err := s.spawnLocked(s.ref.NativeID); err != nil {
			return agent.Accepted{}, err
		}
	}
	id := s.nextIDLocked(in.Ref())
	if err := s.sendLocked(id, in); err != nil {
		return agent.Accepted{}, err
	}
	s.markSeenLocked(in.Ref())
	return agent.Accepted{}, nil
}

func (s *session) sendLocked(id string, in protocol.Input) error {
	if err := s.w.Write(userMessage(in)); err != nil {
		return err
	}
	if s.interruptSent && !s.dec.Busy() {
		s.inputAfterInterrupt = true
	}
	s.dec.NoteInput(id, in.Text())
	return nil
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
		Kind:     protocol.KindAgy,
		Commands: s.dec.Commands,
		Handlers: map[string]slash.Handler{
			"clear": s.resetLocked,
		},
		Fallback: func(ctx context.Context, call slash.Call) (agent.Accepted, error) {
			if s.needsRespawn && !s.dec.Busy() && s.p != nil {
				s.recycleLocked(ctx)
			}
			if s.p == nil {
				if err := s.spawnLocked(s.ref.NativeID); err != nil {
					return agent.Accepted{}, err
				}
			}
			msgIn := protocol.Input{Reminders: call.Input.Reminders, PromptRequest: protocol.Prompt(strings.TrimSpace(call.Input.Text()), "")}
			return agent.Accepted{}, s.sendLocked(call.ID, msgIn)
		},
	}
}

func (s *session) resetLocked(ctx context.Context, call slash.Call) (agent.Accepted, error) {
	old := s.p
	s.p, s.w = nil, nil
	s.gen++
	s.dec.ResetProcess()
	s.dec.ResetTitle()
	s.dec.SessionID = ""
	s.titleGen++
	s.titleDone = false
	s.titleChecking = false
	if s.titleCancel != nil {
		s.titleCancel()
		s.titleCancel = nil
	}
	s.ref = protocol.SessionRef{Kind: protocol.KindAgy}
	if old != nil {
		go func() { _ = old.Stop(context.WithoutCancel(ctx), 2*time.Second) }()
	}
	model := s.dec.Model()
	if model == "" {
		model = s.spec.Model
	}
	s.em.Emit(agent.CommandStarted(call.ID, call.Input.Text())...)
	s.em.Emit(append(agent.SessionReset(s.ref, model, s.dec.Commands()), agent.CommandEnded(call.ID))...)
	// The next input can start a clean process. Publish the reset first.
	return agent.Accepted{Handled: true}, nil
}

func userMessage(in protocol.Input) map[string]any {
	blocks := make([]map[string]any, 0, len(in.Reminders)+1)
	for _, r := range in.Reminders {
		blocks = append(blocks, map[string]any{"type": "text", "text": agent.Reminder(r)})
	}
	if in.Text() != "" || len(blocks) == 0 {
		blocks = append(blocks, map[string]any{"type": "text", "text": in.Text()})
	}
	return map[string]any{
		"event":   "user",
		"message": map[string]any{"content": blocks},
	}
}

// SetConfig updates the model or effort for this session and recycles the
// child process cleanly (immediately if idle, or right after the running turn
// completes) so the next turn resumes with the new flags.
func (s *session) SetConfig(ctx context.Context, configID, value string) (agent.SessionConfig, error) {
	value = strings.TrimSpace(value)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closing {
		return agent.SessionConfig{}, errs.ErrUnavailable
	}
	switch configID {
	case string(protocol.ConfigModel):
		s.spec.Model = value
	case string(protocol.ConfigEffort):
		s.spec.Effort = value
		if s.spec.Options != nil {
			opts := maps.Clone(s.spec.Options)
			delete(opts, "effort")
			s.spec.Options = opts
		}
	default:
		return agent.SessionConfig{}, fmt.Errorf("agy: %w: unsupported config option %q", errs.ErrInvalid, configID)
	}
	if s.p != nil {
		if s.dec.Busy() {
			s.needsRespawn = true
		} else {
			s.recycleLocked(ctx)
		}
	}
	cfg := agent.SessionConfig{Model: s.spec.Model, Effort: s.spec.EffortValue()}
	if cfg.Model != "" || cfg.Effort != "" {
		s.em.Emit(protocol.NewEvent("", protocol.ConfigOptionUpdate(cfg.Model, cfg.Effort)))
	}
	return cfg, nil
}

func (s *session) recycleLocked(ctx context.Context) {
	old := s.p
	s.p, s.w = nil, nil
	s.needsRespawn = false
	s.gen++
	s.dec.ResetProcess()
	if old != nil {
		go func() { _ = old.Stop(context.WithoutCancel(ctx), 2*time.Second) }()
	}
}

func (s *session) Close(ctx context.Context) error {
	s.mu.Lock()
	p := s.p
	titleCancel := s.titleCancel
	s.titleCancel = nil
	emitExit := false
	var ref protocol.SessionRef
	if !s.closing {
		s.closing = true
		if p == nil {
			emitExit = true
			ref = s.ref
		}
	}
	s.mu.Unlock()
	if titleCancel != nil {
		titleCancel()
	}
	if emitExit {
		s.bgWG.Wait()
		s.em.Emit(agent.SessionExited(ref, 0, "closed"))
		s.em.Close()
	}
	var err error
	if p != nil {
		err = p.Stop(ctx, 3*time.Second)
	}
	s.cleanupTemp()
	return err
}

func (s *session) startTitleLookupLocked(convID string) {
	if s.closing || s.titleDone || s.titleChecking || convID == "" || s.titleLookup == nil {
		return
	}
	s.titleChecking = true
	s.titleGen++
	gen := s.titleGen
	tctx, cancel := context.WithCancel(context.Background())
	s.titleCancel = cancel
	s.bgWG.Add(1)
	go s.runTitleLookup(tctx, cancel, gen, convID)
}

func (s *session) runTitleLookup(ctx context.Context, cancel context.CancelFunc, gen uint64, convID string) {
	defer s.bgWG.Done()
	defer cancel()
	defer func() {
		s.mu.Lock()
		if s.titleGen == gen {
			s.titleChecking = false
			s.titleCancel = nil
		}
		s.mu.Unlock()
	}()

	for _, delay := range s.titleRetryDelays {
		if delay > 0 {
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
		}
		qctx, qcancel := context.WithTimeout(ctx, 2*time.Second)
		title, err := s.titleLookup(qctx, convID)
		qcancel()
		if ctx.Err() != nil {
			return
		}
		if err != nil || strings.TrimSpace(title) == "" {
			continue
		}
		s.mu.Lock()
		if s.closing || s.titleGen != gen || s.ref.NativeID != convID {
			s.mu.Unlock()
			return
		}
		ev, emit := s.dec.NoteTitle(title)
		s.titleDone = true
		s.mu.Unlock()
		if emit {
			s.em.Emit(ev)
		}
		return
	}
}

func (s *session) cleanupTemp() {
	if s.tempDir != "" {
		_ = os.RemoveAll(s.tempDir)
	}
}

func (s *session) pump(gen int, p *proc.Proc) {
	r := framing.NewReader(p.Stdout)
	for {
		rec, err := r.Next()
		if err != nil {
			break
		}
		s.mu.Lock()
		if s.gen != gen {
			s.mu.Unlock()
			_ = p.Stdout.Close()
			break
		}
		evs, derr := s.dec.Decode(rec)
		if s.inputAfterInterrupt {
			for _, ev := range evs {
				if _, ok := ev.Update.(acp.SessionUpdateUserMessage); ok {
					s.interruptSent, s.inputAfterInterrupt = false, false
					break
				}
			}
		}
		turn := s.dec.TurnID()
		if s.dec.SessionID != "" {
			s.ref.NativeID = s.dec.SessionID
		}
		turnEnded := false
		for _, ev := range evs {
			if u, ok := ev.Update.(acp.SessionUpdateSessionInfoUpdate); ok && !u.Title.IsZero() {
				s.titleDone = true
			}
			if _, ok := protocol.StateOf(ev.Update).(acp.StateUpdateIdle); ok {
				turnEnded = true
			}
		}
		if derr != nil {
			s.em.Emit(protocol.NewEvent(turn, protocol.Notice(acp.NoticeSeverityWarning, "decode_error", derr.Error())))
		} else {
			s.em.Emit(evs...)
		}
		if turnEnded && s.ref.NativeID != "" {
			s.startTitleLookupLocked(s.ref.NativeID)
		}
		if s.needsRespawn && !s.dec.Busy() {
			s.recycleLocked(context.Background())
			s.mu.Unlock()
			_ = p.Stdout.Close()
			return
		}
		s.mu.Unlock()
		if derr != nil {
			fmt.Fprintf(s.log, "solax: %v\n", derr)
		}
	}
	code, _ := p.Wait()

	s.mu.Lock()
	if s.gen != gen {
		s.mu.Unlock()
		return
	}
	wasInterrupted := s.interruptSent
	closing := s.closing
	if wasInterrupted && !closing {
		evs := s.dec.AbortTurn("")
		s.dec.ResetProcess()
		s.p, s.w = nil, nil
		s.em.Emit(evs...)
		s.mu.Unlock()
		return
	}
	var tail []protocol.Event
	if s.dec.Busy() {
		tail = append(tail, s.dec.AbortTurn("agent process exited")...)
	}
	ref := s.ref
	titleCancel := s.titleCancel
	s.titleCancel = nil
	s.p, s.w = nil, nil
	s.closing = true
	reason := proc.LastLine(p.StderrTail())
	s.mu.Unlock()
	if titleCancel != nil {
		titleCancel()
	}
	s.bgWG.Wait()
	s.em.Emit(append(tail, agent.SessionExited(ref, code, reason))...)
	s.em.Close()
}

func prepareRoleDir(sessionPath string, spec agent.SessionSpec) (roleDir, tempDir string, err error) {
	instr := strings.TrimSpace(spec.Instructions + pluginSkillsText(spec.Plugin))
	if instr == "" && spec.Plugin == "" {
		return "", "", nil
	}
	if sessionPath != "" {
		roleDir = filepath.Join(sessionPath, "overlay")
	} else {
		tempDir, err = os.MkdirTemp("", "solax-agy-*")
		if err != nil {
			return "", "", err
		}
		roleDir = tempDir
	}
	if err := os.MkdirAll(roleDir, 0o700); err != nil {
		if tempDir != "" {
			_ = os.RemoveAll(tempDir)
		}
		return "", "", err
	}
	if spec.Plugin != "" {
		srcSkills := filepath.Join(spec.Plugin, "skills")
		dstSkills := filepath.Join(roleDir, ".agents", "skills")
		_ = copyDir(srcSkills, dstSkills)
	}
	if instr != "" {
		if err := os.WriteFile(filepath.Join(roleDir, "AGENTS.md"), []byte(instr+"\n"), 0o600); err != nil {
			if tempDir != "" {
				_ = os.RemoveAll(tempDir)
			}
			return "", "", err
		}
	}
	return roleDir, tempDir, nil
}

func pluginSkillsText(plugin string) string {
	if plugin == "" {
		return ""
	}
	files, _ := filepath.Glob(filepath.Join(plugin, "skills", "*", "SKILL.md"))
	sort.Strings(files)
	var b strings.Builder
	for _, f := range files {
		text, err := os.ReadFile(f)
		if err != nil {
			continue
		}
		fmt.Fprintf(&b, "\n\n# Skill %s\n\nThe files of this skill are in %s. Read them when the skill tells you to.\n\n%s",
			filepath.Base(filepath.Dir(f)), filepath.Dir(f), strings.TrimSpace(string(text)))
	}
	return b.String()
}

func copyDir(src, dst string) error {
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o700)
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(target, b, 0o600)
	})
}
