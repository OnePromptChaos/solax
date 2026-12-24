package claude

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/austiecodes/solax/internal/agent"
	"github.com/austiecodes/solax/internal/agent/agenttest"
	"github.com/austiecodes/solax/internal/errs"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/command"
	"github.com/austiecodes/solax/pkg/protocol"
)

func fakeCLI(t *testing.T) (bin, argsFile string) {
	t.Helper()
	dir := t.TempDir()
	argsFile = filepath.Join(dir, "args.txt")
	script := "#!/bin/sh\n" +
		"case \"$1\" in --version) echo '9.9.9 (fake)'; exit 0;; esac\n" +
		"echo \"$@\" > " + argsFile + "\n"
	bin = filepath.Join(dir, "fakecc")
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin, argsFile
}

func testSpec(dir string) agent.SessionSpec {
	return agent.SessionSpec{SessionID: "ses_1", Dir: dir, Instructions: "be brief"}
}

func startArgs(t *testing.T, d *Runtime, spec agent.SessionSpec, argsFile string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	s, err := d.Start(ctx, spec)
	if err != nil {
		t.Fatal(err)
	}
	for range s.Events() {
	}
	if s.Ref().Kind != d.Kind() {
		t.Fatalf("ref kind = %q, want %q", s.Ref().Kind, d.Kind())
	}
	b, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestPermissionArgs(t *testing.T) {
	for _, root := range []bool{false, true} {
		euid := 1000
		if root {
			euid = 0
		}
		geteuid = func() int { return euid }
		t.Setenv("IS_SANDBOX", "")
		t.Setenv("CLAUDE_CODE_BUBBLEWRAP", "")
		bin, argsFile := fakeCLI(t)
		d := New(Config{Kind: "fakecc", Binary: bin})
		p, err := d.Probe(context.Background())
		if err != nil || !p.OK || p.Version != "9.9.9 (fake)" {
			t.Fatalf("probe = %+v, %v", p, err)
		}
		args := startArgs(t, d, testSpec(t.TempDir()), argsFile)
		if got := strings.Contains(args, "--dangerously-skip-permissions"); got == root {
			t.Errorf("root=%t: args %q", root, args)
		}
		if !strings.Contains(args, "--permission-mode default --permission-prompt-tool stdio") {
			t.Errorf("root=%t: args %q have no default mode and stdio prompts", root, args)
		}
		if strings.Contains(args, "--effort") {
			t.Errorf("root=%t: empty effort should not pass --effort: %q", root, args)
		}
	}
	geteuid = os.Geteuid
}

func TestEffortArg(t *testing.T) {
	bin, argsFile := fakeCLI(t)
	d := New(Config{Kind: "fakecc", Binary: bin})
	spec := testSpec(t.TempDir())
	spec.Effort = "high"
	args := startArgs(t, d, spec, argsFile)
	if !strings.Contains(args, "--effort high") {
		t.Fatalf("args %q have no --effort high", args)
	}
}

func TestBypassAllowed(t *testing.T) {
	defer func() { geteuid = os.Geteuid }()
	tests := []struct {
		euid int
		env  map[string]string
		want bool
	}{
		{1000, nil, true},
		{-1, nil, true},
		{0, nil, false},
		{0, map[string]string{"IS_SANDBOX": "1"}, true},
		{0, map[string]string{"IS_SANDBOX": "true"}, false},
		{0, map[string]string{"CLAUDE_CODE_BUBBLEWRAP": "True"}, true},
		{0, map[string]string{"CLAUDE_CODE_BUBBLEWRAP": "0"}, false},
	}
	t.Setenv("IS_SANDBOX", "")
	t.Setenv("CLAUDE_CODE_BUBBLEWRAP", "")
	for _, tt := range tests {
		geteuid = func() int { return tt.euid }
		if got := bypassAllowed(tt.env); got != tt.want {
			t.Errorf("euid %d, env %v: got %t, want %t", tt.euid, tt.env, got, tt.want)
		}
	}
}

func scriptCLI(t *testing.T, body string) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "fakecc")
	script := "#!/bin/sh\ncase \"$1\" in --version) echo '9.9.9 (fake)'; exit 0;; esac\n" + body
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin
}

func run(t *testing.T, bin string) []protocol.Event {
	t.Helper()
	d := New(Config{Kind: "fakecc", Binary: bin, StateDir: t.TempDir()})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	s, err := d.Start(ctx, agent.SessionSpec{SessionID: "ses_1", Dir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	var evs []protocol.Event
	for e := range s.Events() {
		evs = append(evs, e)
	}
	return evs
}

func TestAnswerControlRequests(t *testing.T) {
	out := filepath.Join(t.TempDir(), "answers.jsonl")
	run(t, scriptCLI(t, ""+
		`echo '{"type":"control_request","request_id":"r1","request":{"subtype":"can_use_tool","tool_name":"Write","input":{"file_path":"a.txt"}}}'`+"\n"+
		`echo '{"type":"control_request","request_id":"r2","request":{"subtype":"elicitation"}}'`+"\n"+
		"n=0; while IFS= read -r line; do\n"+
		"  case \"$line\" in *'\"control_response\"'*) printf '%s\\n' \"$line\" >> "+out+"; n=$((n+1)); [ $n -ge 2 ] && break;; esac\n"+
		"done\n"))
	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	want := []string{
		`{"response":{"request_id":"r1","response":{"behavior":"allow","updatedInput":{"file_path":"a.txt"}},"subtype":"success"},"type":"control_response"}`,
		`{"response":{"error":"solax: unsupported control request elicitation","request_id":"r2","subtype":"error"},"type":"control_response"}`,
	}
	if len(lines) != len(want) {
		t.Fatalf("answers = %q, want %d lines", lines, len(want))
	}
	for i := range want {
		if lines[i] != want[i] {
			t.Errorf("answer %d = %s, want %s", i, lines[i], want[i])
		}
	}
}

func TestInitCommandsAndClearReset(t *testing.T) {
	reqFile := filepath.Join(t.TempDir(), "in.jsonl")
	bin := scriptCLI(t, ""+
		"while IFS= read -r line; do\n"+
		"  printf '%s\\n' \"$line\" >> "+reqFile+"\n"+
		"  case \"$line\" in\n"+
		"    *'\"subtype\":\"initialize\"'*)\n"+
		`      printf '{"type":"control_response","response":{"subtype":"success","request_id":"solax-init","response":{"commands":[{"name":"clear","description":"Clear history","builtin":true},{"name":"compact","description":"Compact history","argumentHint":"[focus]","builtin":true},{"name":"__internal","description":"hidden","builtin":true},{"name":"verify","description":"Run verify","builtin":false}]}}}\n'`+"\n"+
		"      ;;\n"+
		"    *'/clear'*|*'/new'*)\n"+
		`      printf '{"type":"conversation_reset","session_id":"old-sid"}\n'`+"\n"+
		`      printf '{"type":"system","subtype":"init","session_id":"new-sid","model":"claude-sonnet"}\n'`+"\n"+
		`      printf '{"type":"result","subtype":"success","session_id":"new-sid","result":""}\n'`+"\n"+
		"      break\n"+
		"      ;;\n"+
		"  esac\n"+
		"done\n")
	d := New(Config{Kind: "fakecc", Binary: bin, StateDir: t.TempDir()})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	s, err := d.Start(ctx, agent.SessionSpec{SessionID: "ses_1", Dir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	var cmds []command.Command
	updates := 0
	for e := range s.Events() {
		if u, ok := e.Update.(acp.SessionUpdateAvailableCommandsUpdate); ok {
			// The first update holds the builtin commands of the start.
			if updates++; updates == 2 {
				cmds = command.FromACP(u.AvailableCommands)
				break
			}
		}
	}
	if len(cmds) != 3 {
		t.Fatalf("commands = %+v, want 3 commands (excluding __internal)", cmds)
	}
	if cmds[0].Name != "clear" || cmds[0].Scope != command.ScopeSuper {
		t.Fatalf("clear command = %+v, want super scope", cmds[0])
	}
	if _, err := s.Send(ctx, protocol.Input{Mode: protocol.ModeCommand, Reminders: []string{"should not be sent"}, PromptRequest: protocol.Prompt("/new", "cmd_1")}); err != nil {
		t.Fatal(err)
	}
	var sawUserNew, sawReset, sawTurn bool
	for e := range s.Events() {
		if _, ok := e.Update.(acp.SessionUpdateUserMessage); ok && agenttest.Text(e.Update) == "/new" {
			sawUserNew = true
		}
		if l, ok := protocol.LifecycleOf(e.Update); ok && l.Kind == protocol.LifecycleReset && l.Ref != nil && l.Ref.NativeID == "new-sid" {
			sawReset = true
		}
		if _, ok := agenttest.End(e).(acp.IdleStateUpdateEndTurn); ok {
			sawTurn = true
		}
	}
	if !sawUserNew || !sawReset || !sawTurn || s.Ref().NativeID != "new-sid" {
		t.Fatalf("after /new alias: sawUserNew=%v sawReset=%v sawTurn=%v ref=%+v", sawUserNew, sawReset, sawTurn, s.Ref())
	}
	b, err := os.ReadFile(reqFile)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "should not be sent") || !strings.Contains(string(b), `"/new"`) {
		t.Fatalf("stdin did not send /new without reminders: %s", b)
	}
}

func TestSlashTextKeepsInputsAligned(t *testing.T) {
	bin := scriptCLI(t, ""+
		"while IFS= read -r line; do\n"+
		"  case \"$line\" in\n"+
		"    *'\"text\":\"/context\"'*)\n"+
		`      echo '{"type":"assistant","message":{"id":"m1","role":"assistant","content":[{"type":"text","text":"## Context Usage"}]}}'`+"\n"+
		`      echo '{"type":"result","subtype":"success","result":"## Context Usage"}'`+"\n"+
		"      ;;\n"+
		"    *'\"type\":\"user\"'*)\n"+
		`      echo '{"type":"user","isReplay":true,"message":{"role":"user","content":[{"type":"text","text":"hello"}]}}'`+"\n"+
		`      echo '{"type":"assistant","message":{"id":"m2","role":"assistant","content":[{"type":"text","text":"hi"}]}}'`+"\n"+
		`      echo '{"type":"result","subtype":"success","result":"hi"}'`+"\n"+
		"      ;;\n"+
		"  esac\n"+
		"done\n")
	d := New(Config{Kind: "fakecc", Binary: bin, StateDir: t.TempDir()})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	s, err := d.Start(ctx, agent.SessionSpec{SessionID: "ses_1", Dir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close(ctx)
	var evs []protocol.Event
	turn := func(in protocol.Input) {
		t.Helper()
		if _, err := s.Send(ctx, in); err != nil {
			t.Fatal(err)
		}
		for {
			select {
			case e, ok := <-s.Events():
				if !ok {
					t.Fatalf("events closed after %q: %+v", in.Text(), evs)
				}
				evs = append(evs, e)
				if agenttest.TurnEnded(e) {
					return
				}
			case <-ctx.Done():
				t.Fatalf("the turn did not end after %q: %+v", in.Text(), evs)
			}
		}
	}
	turn(protocol.Input{Mode: protocol.ModePrompt, PromptRequest: protocol.Prompt("/context", "in_1")})
	turn(protocol.Input{Mode: protocol.ModePrompt, PromptRequest: protocol.Prompt("hello", "in_2")})
	var users []string
	var causes []protocol.TurnCause
	for _, e := range evs {
		switch u := e.Update.(type) {
		case acp.SessionUpdateUserMessage:
			users = append(users, string(u.MessageID)+":"+agenttest.Text(e.Update))
		case acp.SessionUpdateStateUpdate:
			if running, ok := u.Value.(acp.StateUpdateRunning); ok {
				causes = append(causes, protocol.CauseOf(running))
			}
		}
	}
	if want := []string{"in_1:/context", "in_2:hello"}; !slices.Equal(users, want) {
		t.Fatalf("user messages = %q, want %q", users, want)
	}
	if want := []protocol.TurnCause{protocol.CauseInput, protocol.CauseInput}; !slices.Equal(causes, want) {
		t.Fatalf("turn causes = %q, want %q", causes, want)
	}
}

func TestRootRefusal(t *testing.T) {
	evs := run(t, scriptCLI(t, "echo '"+rootRefusal+" for security reasons' >&2\nexit 1\n"))
	last := evs[len(evs)-1]
	if l, ok := protocol.LifecycleOf(last.Update); !ok || l.Kind != protocol.LifecycleExited || !strings.Contains(l.Reason, "IS_SANDBOX=1") {
		t.Fatalf("last event = %+v, want an exit that names IS_SANDBOX=1", last)
	}
}

func TestPromptFileOrInline(t *testing.T) {
	for _, inline := range []bool{false, true} {
		bin, argsFile := fakeCLI(t)
		d := New(Config{Kind: "fakecc", Binary: bin, StateDir: t.TempDir(), InlinePrompt: inline})
		args := startArgs(t, d, testSpec(t.TempDir()), argsFile)
		if got := strings.Contains(args, "--append-system-prompt-file "); got == inline {
			t.Errorf("inline=%t: args %q", inline, args)
		}
		if inline && !strings.Contains(args, "--append-system-prompt be brief") {
			t.Errorf("inline: args %q", args)
		}
	}
}

func TestKindDefaults(t *testing.T) {
	if d := New(Config{}); d.Kind() != protocol.KindClaude || d.cfg.Binary != "claude" {
		t.Fatalf("default = %+v", d.cfg)
	}
	if d := New(Config{Kind: "mycc"}); d.cfg.Binary != "mycc" {
		t.Fatalf("mycc binary = %q", d.cfg.Binary)
	}
}

func TestPluginDir(t *testing.T) {
	bin, argsFile := fakeCLI(t)
	d := New(Config{Kind: "fakecc", Binary: bin, StateDir: t.TempDir()})
	spec := testSpec(t.TempDir())
	spec.Plugin = "/assets/plugins/claudecode"
	if args := startArgs(t, d, spec, argsFile); !strings.Contains(args, "--plugin-dir /assets/plugins/claudecode") {
		t.Fatalf("args %q have no --plugin-dir", args)
	}
}

func TestUserMessageReminders(t *testing.T) {
	texts := func(in protocol.Input) []string {
		var out []string
		for _, c := range userMessage(in)["message"].(map[string]any)["content"].([]map[string]any) {
			out = append(out, c["text"].(string))
		}
		return out
	}
	got := texts(protocol.Input{Reminders: []string{"[status] a", "[context]\n- b"}, PromptRequest: protocol.Prompt("hi", "")})
	want := []string{
		"<system-reminder>\n[status] a\n</system-reminder>",
		"<system-reminder>\n[context]\n- b\n</system-reminder>",
		"hi",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("content = %q, want %q", got, want)
	}
	got = texts(protocol.Input{Reminders: []string{"[task tsk_1] agent coder: done"}})
	if want := []string{"<system-reminder>\n[task tsk_1] agent coder: done\n</system-reminder>"}; !slices.Equal(got, want) {
		t.Fatalf("content without text = %q, want %q", got, want)
	}
}

func TestSteerPriorityNextAndConflictWhenIdle(t *testing.T) {
	reqFile := filepath.Join(t.TempDir(), "in.jsonl")
	bin := scriptCLI(t, ""+
		"while IFS= read -r line; do\n"+
		"  printf '%s\\n' \"$line\" >> "+reqFile+"\n"+
		"  case \"$line\" in\n"+
		"    *'\"text\":\"start\"'*)\n"+
		`      echo '{"type":"user","isReplay":true,"message":{"role":"user","content":[{"type":"text","text":"start"}]}}'`+"\n"+
		`      echo '{"type":"assistant","message":{"id":"m1","role":"assistant","content":[{"type":"text","text":"working..."}]}}'`+"\n"+
		"      ;;\n"+
		"    *'\"priority\":\"next\"'*)\n"+
		`      echo '{"type":"result","subtype":"error_during_execution","terminal_reason":"aborted_streaming"}'`+"\n"+
		`      echo '{"type":"user","isReplay":true,"message":{"role":"user","content":[{"type":"text","text":"focus"}]}}'`+"\n"+
		`      echo '{"type":"assistant","message":{"id":"m2","role":"assistant","content":[{"type":"text","text":"focused"}]}}'`+"\n"+
		`      echo '{"type":"result","subtype":"success","result":"focused"}'`+"\n"+
		"      break\n"+
		"      ;;\n"+
		"  esac\n"+
		"done\n")
	d := New(Config{Kind: "fakecc", Binary: bin, StateDir: t.TempDir()})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	s, err := d.Start(ctx, agent.SessionSpec{SessionID: "ses_1", Dir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close(ctx)

	if _, err := s.Send(ctx, protocol.Input{Mode: protocol.ModeSteer, PromptRequest: protocol.Prompt("too early", "s0")}); !errors.Is(err, errs.ErrConflict) {
		t.Fatalf("steer while idle = %v, want ErrConflict", err)
	}
	if _, err := s.Send(ctx, protocol.Input{Mode: protocol.ModePrompt, PromptRequest: protocol.Prompt("start", "p1")}); err != nil {
		t.Fatal(err)
	}
	for e := range s.Events() {
		if agenttest.TurnStarted(e) {
			if run := s.(*session).dec.Run; run == "" || e.TurnID != agent.RunScoped(run, "turn-1") {
				t.Fatalf("turn ID = %q, want turn-1 in run %q", e.TurnID, run)
			}
			break
		}
	}
	if _, err := s.Send(ctx, protocol.Input{Mode: protocol.ModeSteer, PromptRequest: protocol.Prompt("focus", "s1")}); err != nil {
		t.Fatal(err)
	}
	var sawSteer, sawDone bool
	for e := range s.Events() {
		if u, ok := e.Update.(acp.SessionUpdateUserMessage); ok && u.MessageID == "s1" {
			sawSteer = true
		}
		if end, ok := agenttest.End(e).(acp.IdleStateUpdateEndTurn); ok {
			answer, _ := protocol.Answer(end)
			sawDone = answer == "focused"
			break
		}
	}
	if !sawSteer || !sawDone {
		t.Fatalf("sawSteer=%v sawDone=%v", sawSteer, sawDone)
	}
	b, err := os.ReadFile(reqFile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"priority":"next"`) || !strings.Contains(string(b), `"uuid":"`) {
		t.Fatalf("stdin did not include priority:next and uuid:\n%s", b)
	}
}

func TestSetConfigLiveModelAndEffort(t *testing.T) {
	reqFile := filepath.Join(t.TempDir(), "in.jsonl")
	bin := scriptCLI(t, ""+
		"effort=xhigh\n"+
		"model=claude-opus-5-5\n"+
		"while IFS= read -r line; do\n"+
		"  printf '%s\\n' \"$line\" >> "+reqFile+"\n"+
		"  rid=$(printf '%s' \"$line\" | sed -n 's/.*\"request_id\":\"\\([^\"]*\\)\".*/\\1/p')\n"+
		"  case \"$line\" in\n"+
		"    *'\"subtype\":\"get_settings\"'*)\n"+
		"      printf '{\"type\":\"control_response\",\"response\":{\"subtype\":\"success\",\"request_id\":\"%s\",\"response\":{\"applied\":{\"model\":\"%s\",\"effort\":\"%s\"}}}}\\n' \"$rid\" \"$model\" \"$effort\"\n"+
		"      ;;\n"+
		"    *'\"subtype\":\"apply_flag_settings\"'*)\n"+
		"      next=$(printf '%s' \"$line\" | sed -n 's/.*\"effortLevel\":\"\\([^\"]*\\)\".*/\\1/p')\n"+
		"      if [ -n \"$next\" ]; then effort=\"$next\"; else effort=medium; fi\n"+
		"      printf '{\"type\":\"control_response\",\"response\":{\"subtype\":\"success\",\"request_id\":\"%s\"}}\\n' \"$rid\"\n"+
		"      ;;\n"+
		"    *'\"subtype\":\"set_model\"'*)\n"+
		"      case \"$line\" in\n"+
		"        *'\"model\":\"bad-model\"'*)\n"+
		"          printf '{\"type\":\"control_response\",\"response\":{\"subtype\":\"error\",\"request_id\":\"%s\",\"error\":\"invalid model\"}}\\n' \"$rid\"\n"+
		"          ;;\n"+
		"        *'\"model\":\"sonnet\"'*)\n"+
		"          model=claude-sonnet-5-5\n"+
		"          printf '{\"type\":\"control_response\",\"response\":{\"subtype\":\"success\",\"request_id\":\"%s\",\"response\":{\"model\":\"%s\"}}}\\n' \"$rid\" \"$model\"\n"+
		"          ;;\n"+
		"        *)\n"+
		"          model=claude-opus-5-5\n"+
		"          printf '{\"type\":\"control_response\",\"response\":{\"subtype\":\"success\",\"request_id\":\"%s\",\"response\":{\"model\":\"%s\"}}}\\n' \"$rid\" \"$model\"\n"+
		"          ;;\n"+
		"      esac\n"+
		"      ;;\n"+
		"  esac\n"+
		"done\n")
	d := New(Config{Kind: protocol.KindClaude, Binary: bin, StateDir: t.TempDir()})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	s, err := d.Start(ctx, agent.SessionSpec{SessionID: "ses_cc", Dir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close(ctx)

	cfg, ok := s.(agent.Configurable)
	if !ok {
		t.Fatal("claude session does not implement agent.Configurable")
	}
	if _, err := cfg.SetConfig(ctx, string(protocol.ConfigEffort), "banana"); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("invalid effort err = %v, want ErrInvalid", err)
	}
	got, err := cfg.SetConfig(ctx, string(protocol.ConfigEffort), "low")
	if err != nil || got.Effort != "low" {
		t.Fatalf("set effort low = (%+v, %v)", got, err)
	}
	got, err = cfg.SetConfig(ctx, string(protocol.ConfigEffort), "max")
	if err != nil || got.Effort != "max" {
		t.Fatalf("set effort max = (%+v, %v)", got, err)
	}
	// Reset effort restores initial xhigh observed via get_settings before first change.
	got, err = cfg.SetConfig(ctx, string(protocol.ConfigEffort), "")
	if err != nil || got.Effort != "xhigh" {
		t.Fatalf("reset effort = (%+v, %v), want xhigh", got, err)
	}

	if _, err := cfg.SetConfig(ctx, string(protocol.ConfigModel), "bad-model"); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("bad model err = %v, want ErrInvalid", err)
	}
	got, err = cfg.SetConfig(ctx, string(protocol.ConfigModel), "sonnet")
	if err != nil || got.Model != "claude-sonnet-5-5" || got.Effort != "xhigh" {
		t.Fatalf("set model sonnet = (%+v, %v)", got, err)
	}
	got, err = cfg.SetConfig(ctx, string(protocol.ConfigModel), "")
	if err != nil || got.Model != "claude-opus-5-5" {
		t.Fatalf("reset model = (%+v, %v), want claude-opus-5-5", got, err)
	}

	b, err := os.ReadFile(reqFile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"subtype":"apply_flag_settings"`) || !strings.Contains(string(b), `"effortLevel":"max"`) || !strings.Contains(string(b), `"model":"default"`) {
		t.Fatalf("unexpected control requests:\n%s", b)
	}
}

func TestSetConfigResetAfterExplicitStartClearsOverride(t *testing.T) {
	reqFile := filepath.Join(t.TempDir(), "in.jsonl")
	bin := scriptCLI(t, ""+
		"effort=high\n"+
		"model=claude-sonnet-5-5\n"+
		"while IFS= read -r line; do\n"+
		"  printf '%s\\n' \"$line\" >> "+reqFile+"\n"+
		"  rid=$(printf '%s' \"$line\" | sed -n 's/.*\"request_id\":\"\\([^\"]*\\)\".*/\\1/p')\n"+
		"  case \"$line\" in\n"+
		"    *'\"subtype\":\"get_settings\"'*)\n"+
		"      printf '{\"type\":\"control_response\",\"response\":{\"subtype\":\"success\",\"request_id\":\"%s\",\"response\":{\"applied\":{\"model\":\"%s\",\"effort\":\"%s\"}}}}\\n' \"$rid\" \"$model\" \"$effort\"\n"+
		"      ;;\n"+
		"    *'\"subtype\":\"apply_flag_settings\"'*)\n"+
		"      if printf '%s' \"$line\" | grep -q '\"effortLevel\":null'; then effort=medium; fi\n"+
		"      printf '{\"type\":\"control_response\",\"response\":{\"subtype\":\"success\",\"request_id\":\"%s\"}}\\n' \"$rid\"\n"+
		"      ;;\n"+
		"    *'\"subtype\":\"set_model\"'*)\n"+
		"      if printf '%s' \"$line\" | grep -q '\"model\":\"default\"'; then model=claude-opus-5-5; fi\n"+
		"      printf '{\"type\":\"control_response\",\"response\":{\"subtype\":\"success\",\"request_id\":\"%s\",\"response\":{\"model\":\"%s\"}}}\\n' \"$rid\" \"$model\"\n"+
		"      ;;\n"+
		"  esac\n"+
		"done\n")
	d := New(Config{Kind: protocol.KindClaude, Binary: bin, StateDir: t.TempDir()})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	s, err := d.Start(ctx, agent.SessionSpec{SessionID: "ses_cc_override", Dir: t.TempDir(), Model: "sonnet", Effort: "high"})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close(ctx)

	cfg := s.(agent.Configurable)
	got, err := cfg.SetConfig(ctx, string(protocol.ConfigModel), "")
	if err != nil || got.Model != "claude-opus-5-5" {
		t.Fatalf("reset model after explicit start = (%+v, %v), want claude-opus-5-5", got, err)
	}
	got, err = cfg.SetConfig(ctx, string(protocol.ConfigEffort), "")
	if err != nil || got.Effort != "medium" {
		t.Fatalf("reset effort after explicit start = (%+v, %v), want medium", got, err)
	}
	b, err := os.ReadFile(reqFile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"model":"default"`) || !strings.Contains(string(b), `"effortLevel":null`) {
		t.Fatalf("control requests did not reset to runtime defaults:\n%s", b)
	}
}

func TestSetConfigUnsupportedAndExited(t *testing.T) {
	bin := scriptCLI(t, ""+
		"while IFS= read -r line; do\n"+
		"  rid=$(printf '%s' \"$line\" | sed -n 's/.*\"request_id\":\"\\([^\"]*\\)\".*/\\1/p')\n"+
		"  case \"$line\" in\n"+
		"    *'\"subtype\":\"apply_flag_settings\"'*)\n"+
		"      printf '{\"type\":\"control_response\",\"response\":{\"subtype\":\"error\",\"request_id\":\"%s\",\"error\":\"unknown control request: apply_flag_settings\"}}\\n' \"$rid\"\n"+
		"      exit 0\n"+
		"      ;;\n"+
		"  esac\n"+
		"done\n")
	d := New(Config{Kind: protocol.KindClaude, Binary: bin, StateDir: t.TempDir()})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	s, err := d.Start(ctx, agent.SessionSpec{SessionID: "ses_old", Dir: t.TempDir(), Effort: "medium"})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close(ctx)

	cfg := s.(agent.Configurable)
	if _, err := cfg.SetConfig(ctx, string(protocol.ConfigEffort), "high"); !errors.Is(err, errors.ErrUnsupported) {
		t.Fatalf("unsupported apply_flag_settings err = %v, want ErrUnsupported", err)
	}
	for range s.Events() {
	}
	if _, err := cfg.SetConfig(ctx, string(protocol.ConfigEffort), "low"); !errors.Is(err, errs.ErrUnavailable) {
		t.Fatalf("after exit err = %v, want ErrUnavailable", err)
	}
}

func TestAutoTitleControlRequestAndDedup(t *testing.T) {
	reqFile := filepath.Join(t.TempDir(), "in.jsonl")
	bin := scriptCLI(t, ""+
		"while IFS= read -r line; do\n"+
		"  printf '%s\\n' \"$line\" >> "+reqFile+"\n"+
		"  rid=$(printf '%s' \"$line\" | sed -n 's/.*\"request_id\":\"\\([^\"]*\\)\".*/\\1/p')\n"+
		"  case \"$line\" in\n"+
		"    *'\"subtype\":\"generate_session_title\"'*)\n"+
		`      printf '{"type":"system","subtype":"session_title_changed","title":"WebSocket Reconnect Fix"}\n'`+"\n"+
		`      printf '{"type":"control_response","response":{"subtype":"success","request_id":"%s","response":{"title":"WebSocket Reconnect Fix"}}}\n' "$rid"`+"\n"+
		"      ;;\n"+
		"    *'\"type\":\"user\"'*)\n"+
		`      printf '{"type":"user","isReplay":true,"message":{"role":"user","content":[{"type":"text","text":"Investigate why WebSocket drops"}]}}\n'`+"\n"+
		`      printf '{"type":"assistant","message":{"id":"m1","role":"assistant","content":[{"type":"text","text":"Checking now"}]}}\n'`+"\n"+
		`      printf '{"type":"result","subtype":"success","result":"Checking now"}\n'`+"\n"+
		"      ;;\n"+
		"  esac\n"+
		"done\n")
	d := New(Config{Kind: protocol.KindClaude, Binary: bin, StateDir: t.TempDir()})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	s, err := d.Start(ctx, agent.SessionSpec{SessionID: "ses_title", Dir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close(ctx)

	// Substantive prompt triggers generate_session_title control request.
	if _, err := s.Send(ctx, protocol.Input{
		Mode:          protocol.ModePrompt,
		PromptRequest: protocol.Prompt("Investigate why WebSocket drops", "in_1"),
	}); err != nil {
		t.Fatal(err)
	}

	var titles []string
	var turnEnded bool
	for !(turnEnded && len(titles) > 0) {
		select {
		case e := <-s.Events():
			if u, ok := e.Update.(acp.SessionUpdateSessionInfoUpdate); ok {
				titles = append(titles, u.Title.Or(""))
			}
			if agenttest.TurnEnded(e) {
				turnEnded = true
			}
		case <-ctx.Done():
			t.Fatalf("timed out waiting for title (titles=%v, turnEnded=%v)", titles, turnEnded)
		}
	}
	// Allow control_response to arrive and verify dedup prevents duplicate emission.
	time.Sleep(50 * time.Millisecond)
drain:
	for {
		select {
		case e := <-s.Events():
			if u, ok := e.Update.(acp.SessionUpdateSessionInfoUpdate); ok {
				titles = append(titles, u.Title.Or(""))
			}
		default:
			break drain
		}
	}
	if want := []string{"WebSocket Reconnect Fix"}; !slices.Equal(titles, want) {
		t.Fatalf("titles = %q, want single deduplicated %q", titles, want)
	}

	b, err := os.ReadFile(reqFile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `"subtype":"generate_session_title"`) || !strings.Contains(string(b), `"persist":true`) {
		t.Fatalf("missing generate_session_title control_request:\n%s", b)
	}
}

func TestAutoTitleResetCancelsStaleGeneration(t *testing.T) {
	bin := scriptCLI(t, ""+
		"first_rid=''\n"+
		"while IFS= read -r line; do\n"+
		"  rid=$(printf '%s' \"$line\" | sed -n 's/.*\"request_id\":\"\\([^\"]*\\)\".*/\\1/p')\n"+
		"  case \"$line\" in\n"+
		"    *'\"subtype\":\"generate_session_title\"'*)\n"+
		"      if [ -z \"$first_rid\" ]; then\n"+
		"        first_rid=\"$rid\"\n"+
		"      else\n"+
		`        printf '{"type":"control_response","response":{"subtype":"success","request_id":"%s","response":{"title":"Fresh Session Title"}}}\n' "$rid"`+"\n"+
		"      fi\n"+
		"      ;;\n"+
		"    *'/clear'*)\n"+
		`      printf '{"type":"conversation_reset","session_id":"old-sid"}\n'`+"\n"+
		`      printf '{"type":"system","subtype":"init","session_id":"new-sid","model":"claude-sonnet"}\n'`+"\n"+
		`      printf '{"type":"result","subtype":"success","session_id":"new-sid","result":""}\n'`+"\n"+
		"      if [ -n \"$first_rid\" ]; then\n"+
		`        printf '{"type":"control_response","response":{"subtype":"success","request_id":"%s","response":{"title":"Stale Old Title"}}}\n' "$first_rid"`+"\n"+
		"      fi\n"+
		"      ;;\n"+
		"    *'\"type\":\"user\"'*)\n"+
		`      printf '{"type":"user","isReplay":true,"message":{"role":"user","content":[{"type":"text","text":"prompt"}]}}\n'`+"\n"+
		`      printf '{"type":"assistant","message":{"id":"m1","role":"assistant","content":[{"type":"text","text":"ok"}]}}\n'`+"\n"+
		`      printf '{"type":"result","subtype":"success","result":"ok"}\n'`+"\n"+
		"      ;;\n"+
		"  esac\n"+
		"done\n")
	d := New(Config{Kind: protocol.KindClaude, Binary: bin, StateDir: t.TempDir()})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	s, err := d.Start(ctx, agent.SessionSpec{SessionID: "ses_reset_title", Dir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close(ctx)

	if _, err := s.Send(ctx, protocol.Input{Mode: protocol.ModePrompt, PromptRequest: protocol.Prompt("Old substantive prompt text", "in_1")}); err != nil {
		t.Fatal(err)
	}
	for e := range s.Events() {
		if agenttest.TurnEnded(e) {
			break
		}
	}
	if _, err := s.Send(ctx, protocol.Input{Mode: protocol.ModeCommand, PromptRequest: protocol.Prompt("/clear", "in_2")}); err != nil {
		t.Fatal(err)
	}
	for e := range s.Events() {
		if agenttest.TurnEnded(e) {
			break
		}
	}
	if _, err := s.Send(ctx, protocol.Input{Mode: protocol.ModePrompt, PromptRequest: protocol.Prompt("New substantive prompt text", "in_3")}); err != nil {
		t.Fatal(err)
	}
	var titles []string
	var turnEnded bool
	for !(turnEnded && len(titles) > 0) {
		select {
		case e := <-s.Events():
			if u, ok := e.Update.(acp.SessionUpdateSessionInfoUpdate); ok {
				titles = append(titles, u.Title.Or(""))
			}
			if agenttest.TurnEnded(e) {
				turnEnded = true
			}
		case <-ctx.Done():
			t.Fatalf("timed out waiting for fresh title (got %v)", titles)
		}
	}
	if want := []string{"Fresh Session Title"}; !slices.Equal(titles, want) {
		t.Fatalf("titles = %q, want %q", titles, want)
	}
}
