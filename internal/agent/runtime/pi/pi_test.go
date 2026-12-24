package pi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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

func fakePi(t *testing.T) (bin, reqFile string) {
	t.Helper()
	dir := t.TempDir()
	reqFile = filepath.Join(dir, "requests.jsonl")
	script := `#!/bin/sh
case "$1" in --version) echo '1.7.0 (fake)'; exit 0;; esac
printf '%s\n' "$*" > ` + filepath.Join(dir, "args") + `
sid="sid-1"
sfile="/tmp/sid-1.jsonl"
while IFS= read -r line; do
  printf '%s\n' "$line" >> ` + reqFile + `
  id=$(printf '%s' "$line" | sed -n 's/.*"id":"\([^"]*\)".*/\1/p')
  case "$line" in
    *'"type":"get_state"'*)
      printf '{"id":"%s","type":"response","command":"get_state","success":true,"data":{"sessionId":"%s","sessionFile":"%s","model":{"id":"m1"}}}\n' "$id" "$sid" "$sfile"
      ;;
    *'"type":"get_commands"'*)
      printf '{"id":"%s","type":"response","command":"get_commands","success":true,"data":{"commands":[{"name":"think-full","description":"Toggle full thinking","source":"extension"},{"name":"skill:demo","description":"Demo skill","source":"skill"}]}}\n' "$id"
      ;;
    *'"type":"new_session"'*)
      sid="sid-2"
      sfile="/tmp/sid-2.jsonl"
      printf '{"id":"%s","type":"response","command":"new_session","success":true,"data":{"cancelled":false}}\n' "$id"
      ;;
    *'"customInstructions":"abort"'*)
      printf '{"type":"compaction_start","reason":"manual"}\n'
      printf '{"type":"compaction_end","reason":"manual","aborted":true}\n'
      printf '{"id":"%s","type":"response","command":"compact","success":false,"error":"Compaction cancelled"}\n' "$id"
      ;;
    *'"customInstructions":"fail"'*)
      printf '{"type":"compaction_start","reason":"manual"}\n'
      printf '{"type":"compaction_end","reason":"manual","aborted":false,"errorMessage":"Compaction failed: boom"}\n'
      printf '{"id":"%s","type":"response","command":"compact","success":false,"error":"boom"}\n' "$id"
      ;;
    *'"customInstructions":"refuse"'*)
      printf '{"id":"%s","type":"response","command":"compact","success":false,"error":"Unknown command: compact"}\n' "$id"
      ;;
    *'"type":"compact"'*)
      printf '{"type":"compaction_start","reason":"manual"}\n'
      printf '{"type":"compaction_end","reason":"manual","aborted":false}\n'
      printf '{"id":"%s","type":"response","command":"compact","success":true}\n' "$id"
      ;;
    *'"message":"compact then refuse"'*)
      printf '{"type":"compaction_start","reason":"threshold"}\n'
      printf '{"type":"compaction_end","reason":"threshold","aborted":false}\n'
      printf '{"id":"%s","type":"response","command":"prompt","success":false,"error":"boom"}\n' "$id"
      ;;
    *'"message":"/think-full"'*)
      printf '{"type":"extension_ui_request","id":"u1","method":"notify","message":"Thinking: full text"}\n'
      printf '{"id":"%s","type":"response","command":"prompt","success":true,"data":{"disposition":"handled"}}\n' "$id"
      ;;
    *'"type":"prompt"'*)
      printf 'extension banner: plain text on stdout\n'
      printf '{"id":"%s","type":"response","command":"prompt","success":true,"data":{"disposition":"started"}}\n' "$id"
      printf '{"type":"agent_start"}\n'
      printf '{"type":"turn_start"}\n'
      printf '{"type":"message_start","message":{"role":"system","content":""}}\n'
      printf '{"type":"message_end","message":{"role":"system","content":""}}\n'
      printf '{"type":"message_start","message":{"role":"user","content":[{"type":"text","text":"hi"}]}}\n'
      printf '{"type":"message_end","message":{"role":"user","content":[{"type":"text","text":"hi"}]}}\n'
      printf '{"type":"message_start","message":{"role":"assistant","content":[],"stopReason":"pending"}}\n'
      printf '{"type":"message_update","assistantMessageEvent":{"type":"thinking_start","contentIndex":0}}\n'
      printf '{"type":"message_update","assistantMessageEvent":{"type":"thinking_delta","contentIndex":0,"delta":"hm"}}\n'
      printf '{"type":"message_update","assistantMessageEvent":{"type":"text_start","contentIndex":1}}\n'
      printf '{"type":"message_update","assistantMessageEvent":{"type":"text_delta","contentIndex":1,"delta":"done"}}\n'
      printf '{"type":"message_end","message":{"role":"assistant","content":[{"type":"thinking","thinking":"hm"},{"type":"text","text":"done"}],"stopReason":"stop"}}\n'
      printf '{"type":"turn_end","message":{"role":"assistant","content":[{"type":"thinking","thinking":"hm"},{"type":"text","text":"done"}],"stopReason":"stop"},"toolResults":[]}\n'
      printf '{"type":"agent_end"}\n'
      printf '{"type":"agent_settled","aborted":false}\n'
      ;;
  esac
done
`
	bin = filepath.Join(dir, "fakepi")
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin, reqFile
}

func runScoped(s agent.Session, id string) string {
	return agent.RunScoped(s.(*session).dec.Run, id)
}

func started(t *testing.T, s agent.Session) []protocol.Event {
	t.Helper()
	return collectUntil(t, s.Events(), agenttest.Tagged(protocol.LifecycleStarted))
}

func collectUntil(t *testing.T, ch <-chan protocol.Event, stop func(protocol.Event) bool) []protocol.Event {
	t.Helper()
	var out []protocol.Event
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	for {
		select {
		case e, ok := <-ch:
			if !ok {
				t.Fatalf("events closed early after %d events", len(out))
			}
			out = append(out, e)
			if stop(e) {
				return out
			}
		case <-timer.C:
			t.Fatalf("timeout waiting for event; got %d events: %+v", len(out), out)
		}
	}
}

func TestCommandsDiscoveryAndExecution(t *testing.T) {
	bin, reqFile := fakePi(t)
	rt := New(Config{Binary: bin, StateDir: t.TempDir()})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	p, err := rt.Probe(ctx)
	if err != nil || !p.OK || len(p.Commands) < 3 || p.Commands[0].Name != "new" || p.Commands[0].Scope != command.ScopeSuper {
		t.Fatalf("probe = %+v, err=%v", p, err)
	}
	if tree, ok := command.Match(p.Commands, "tree"); !ok || tree.Unsupported != command.UnsupportedTerminal {
		t.Fatalf("tree command = (%+v, %v), want terminal unsupported", tree, ok)
	}

	s, err := rt.Start(ctx, agent.SessionSpec{SessionID: "ses_1", Dir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close(ctx)

	evs := started(t, s)
	cmds, _ := evs[0].Update.(acp.SessionUpdateAvailableCommandsUpdate)
	if got := len(cmds.AvailableCommands); got != 9 {
		t.Fatalf("commands = %+v, want 9 (2 builtin + 2 discovered + 5 terminal)", cmds.AvailableCommands)
	}

	acc, err := s.Send(ctx, protocol.Input{Mode: protocol.ModeCommand, PromptRequest: protocol.Prompt("/clear", "c1")})
	if err != nil || !acc.Handled {
		t.Fatalf("/clear alias = (%+v, %v), want handled", acc, err)
	}
	evs = collectUntil(t, s.Events(), agenttest.TurnEnded)
	var sawReset bool
	for _, e := range evs {
		if l, ok := protocol.LifecycleOf(e.Update); ok && l.Kind == protocol.LifecycleReset && l.Ref != nil && l.Ref.NativeID == "sid-2" && l.Ref.Path == "/tmp/sid-2.jsonl" {
			sawReset = true
		}
	}
	if !sawReset || s.Ref().NativeID != "sid-2" {
		t.Fatalf("after /clear: sawReset=%v ref=%+v evs=%+v", sawReset, s.Ref(), evs)
	}

	acc, err = s.Send(ctx, protocol.Input{Mode: protocol.ModeCommand, PromptRequest: protocol.Prompt("/tree", "c_unsup")})
	if err != nil || !acc.Handled {
		t.Fatalf("/tree = (%+v, %v), want handled unsupported notice", acc, err)
	}
	evs = collectUntil(t, s.Events(), agenttest.TurnEnded)
	var sawUnsup bool
	for _, e := range evs {
		if n, ok := e.Update.(acp.SessionUpdateNotice); ok && protocol.NoticeCode(n) == "command_unsupported" {
			sawUnsup = true
		}
	}
	if !sawUnsup {
		t.Fatalf("after /tree: missing command_unsupported in %+v", evs)
	}

	acc, err = s.Send(ctx, protocol.Input{Mode: protocol.ModeCommand, PromptRequest: protocol.Prompt("/compact keep auth", "c2")})
	if err != nil || acc.Handled {
		t.Fatalf("/compact = (%+v, %v), want async non-handled", acc, err)
	}
	evs = collectUntil(t, s.Events(), agenttest.TurnEnded)
	agenttest.CheckTurns(t, evs)
	var sawCompact bool
	for _, e := range evs {
		if agenttest.TurnStarted(e) && e.TurnID != "c2" {
			t.Fatalf("/compact started turn %q, want only its own turn c2", e.TurnID)
		}
		if c, ok := e.Update.(acp.SessionUpdateCompactionUpdate); ok && c.Status.Or("") == acp.CompactionStatusCompleted {
			sawCompact = true
		}
	}
	if !sawCompact {
		t.Fatalf("after /compact: no completed compaction in %+v", evs)
	}

	acc, err = s.Send(ctx, protocol.Input{Mode: protocol.ModeCommand, Reminders: []string{"ignored"}, PromptRequest: protocol.Prompt("/think-full", "c3")})
	if err != nil || !acc.Handled {
		t.Fatalf("/think-full = (%+v, %v), want handled", acc, err)
	}
	evs = collectUntil(t, s.Events(), agenttest.TurnEnded)
	var sawNotify bool
	for _, e := range evs {
		if n, ok := e.Update.(acp.SessionUpdateNotice); ok && n.Title == "Thinking: full text" && n.Severity == acp.NoticeSeverityInfo {
			sawNotify = true
		}
	}
	if !sawNotify {
		t.Fatalf("after /think-full: no notify event in %+v", evs)
	}

	acc, err = s.Send(ctx, protocol.Input{Mode: protocol.ModeCommand, Reminders: []string{"ignored"}, PromptRequest: protocol.Prompt("/skill:demo run it", "c4")})
	if err != nil || acc.Handled {
		t.Fatalf("/skill:demo = (%+v, %v), want started turn", acc, err)
	}
	evs = collectUntil(t, s.Events(), agenttest.TurnEnded)
	if _, ok := agenttest.End(evs[len(evs)-1]).(acp.IdleStateUpdateEndTurn); !ok {
		t.Fatalf("skill turn = %+v, want end_turn", evs[len(evs)-1])
	}

	b, err := os.ReadFile(reqFile)
	if err != nil {
		t.Fatal(err)
	}
	var compactInstr, skillMsg string
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		var req map[string]any
		if json.Unmarshal([]byte(line), &req) != nil {
			continue
		}
		if req["type"] == "compact" {
			compactInstr, _ = req["customInstructions"].(string)
		}
		if req["type"] == "prompt" {
			if m, _ := req["message"].(string); strings.HasPrefix(m, "/skill:") {
				skillMsg = m
			}
		}
	}
	if compactInstr != "keep auth" {
		t.Errorf("compact customInstructions = %q, want %q", compactInstr, "keep auth")
	}
	if skillMsg != "/skill:demo run it" {
		t.Errorf("skill prompt message = %q, want raw command without reminders", skillMsg)
	}
}

func TestResumeKeepsSessionDir(t *testing.T) {
	bin, reqFile := fakePi(t)
	state := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	spec := agent.SessionSpec{
		SessionID: "ses_1", Dir: t.TempDir(), Effort: "high", Plugin: "/assets/plugins/pi",
		Resume: &protocol.SessionRef{Kind: protocol.KindPi, Path: "/old/s.jsonl"},
	}
	s, err := New(Config{Binary: bin, StateDir: state}).Start(ctx, spec)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close(ctx)
	b, err := os.ReadFile(filepath.Join(filepath.Dir(reqFile), "args"))
	if err != nil {
		t.Fatal(err)
	}
	args := strings.TrimSpace(string(b))
	for _, want := range []string{"--session-dir " + state, "--session /old/s.jsonl", "--thinking high", "-e " + spec.Plugin} {
		if !strings.Contains(args, want) {
			t.Fatalf("args %q have no %q", args, want)
		}
	}
	if strings.Contains(args, "--no-session") {
		t.Fatalf("args %q have --no-session", args)
	}
}

func TestPromptCompletesItems(t *testing.T) {
	bin, _ := fakePi(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	s, err := New(Config{Binary: bin, StateDir: t.TempDir()}).Start(ctx, agent.SessionSpec{SessionID: "ses_1", Dir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close(ctx)
	started(t, s)

	if _, err := s.Send(ctx, protocol.Input{Mode: protocol.ModePrompt, PromptRequest: protocol.Prompt("hi", "p1")}); err != nil {
		t.Fatal(err)
	}
	evs := collectUntil(t, s.Events(), agenttest.TurnEnded)
	turn := runScoped(s, "turn-1")
	want := []string{
		"user_message p1",
		turn + " running input",
		turn + " agent_thought " + turn + ":m1:0 start",
		turn + " agent_thought_chunk " + turn + ":m1:0",
		turn + " agent_message " + turn + ":m1:1 start",
		turn + " agent_message_chunk " + turn + ":m1:1",
		turn + " agent_thought " + turn + ":m1:0",
		turn + " agent_message " + turn + ":m1:1",
		turn + " end_turn",
	}
	if got := agenttest.Lines(evs); !slices.Equal(got, want) {
		t.Fatalf("events = %q, want %q", got, want)
	}
	end, _ := agenttest.End(evs[len(evs)-1]).(acp.IdleStateUpdateEndTurn)
	if answer, ok := protocol.Answer(end); !ok || answer != "done" {
		t.Fatalf("turn answer = %q, want %q", answer, "done")
	}
}

func TestRunsOfOneSessionHaveDistinctIDs(t *testing.T) {
	bin, _ := fakePi(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	seen := map[string]int{}
	for run := range 2 {
		s, err := New(Config{Binary: bin, StateDir: t.TempDir()}).Start(ctx, agent.SessionSpec{SessionID: "ses_1", Dir: t.TempDir()})
		if err != nil {
			t.Fatal(err)
		}
		started(t, s)
		if _, err := s.Send(ctx, protocol.Input{Mode: protocol.ModePrompt, PromptRequest: protocol.Prompt("hi", fmt.Sprintf("p%d", run))}); err != nil {
			t.Fatal(err)
		}
		for _, e := range collectUntil(t, s.Events(), agenttest.TurnEnded) {
			for _, id := range []string{e.TurnID, agenttest.ID(e.Update)} {
				if prev, ok := seen[id]; ok && prev != run {
					t.Fatalf("run %d repeats ID %q of run %d", run, id, prev)
				}
				if id != "" {
					seen[id] = run
				}
			}
		}
		s.Close(ctx)
	}
}

func TestPromptRefusedAfterCompaction(t *testing.T) {
	bin, _ := fakePi(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	s, err := New(Config{Binary: bin, StateDir: t.TempDir()}).Start(ctx, agent.SessionSpec{SessionID: "ses_1", Dir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close(ctx)
	started(t, s)

	if _, err := s.Send(ctx, protocol.Input{Mode: protocol.ModePrompt, PromptRequest: protocol.Prompt("compact then refuse", "p1")}); err == nil {
		t.Fatal("Send succeeded, want the prompt error")
	}
	evs := collectUntil(t, s.Events(), agenttest.TurnEnded)
	turn := runScoped(s, "turn-1")
	want := []string{
		"user_message p1",
		turn + " running input",
		turn + " compaction_update " + turn + ":compact-1 in_progress",
		turn + " compaction_update " + turn + ":compact-1 completed",
		turn + " error",
	}
	if got := agenttest.Lines(evs); !slices.Equal(got, want) {
		t.Fatalf("events = %q, want %q", got, want)
	}

	if _, err := s.Send(ctx, protocol.Input{Mode: protocol.ModePrompt, PromptRequest: protocol.Prompt("hello", "p2")}); err != nil {
		t.Fatal(err)
	}
	evs = collectUntil(t, s.Events(), agenttest.TurnEnded)
	turn = runScoped(s, "turn-2")
	lines := agenttest.Lines(evs)
	if !slices.Contains(lines, turn+" running input") || lines[len(lines)-1] != turn+" end_turn" {
		t.Fatalf("next prompt events = %q, want %s started by the input and ended", lines, turn)
	}
}

func TestCompactOutcomes(t *testing.T) {
	bin, _ := fakePi(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	s, err := New(Config{Binary: bin, StateDir: t.TempDir()}).Start(ctx, agent.SessionSpec{SessionID: "ses_1", Dir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close(ctx)
	started(t, s)

	n := 0
	for _, tc := range []struct {
		args       string
		wantStatus acp.CompactionStatus
		wantNotice string
	}{
		{"abort", acp.CompactionStatusCancelled, ""},
		{"fail", acp.CompactionStatusFailed, ""},
		{"refuse", "", "Unknown command: compact"},
		{"keep auth", acp.CompactionStatusCompleted, ""},
	} {
		acc, err := s.Send(ctx, protocol.Input{Mode: protocol.ModeCommand, PromptRequest: protocol.Prompt("/compact "+tc.args, "c-"+tc.args)})
		if err != nil || acc.Handled {
			t.Fatalf("/compact %s = (%+v, %v), want async non-handled", tc.args, acc, err)
		}
		if tc.wantStatus != "" {
			n++
		}
		evs := collectUntil(t, s.Events(), agenttest.TurnEnded)
		var status acp.CompactionStatus
		var notices []string
		for _, e := range evs {
			if agenttest.TurnStarted(e) && e.TurnID != "c-"+tc.args {
				t.Fatalf("/compact %s opened another turn: %+v", tc.args, evs)
			}
			switch u := e.Update.(type) {
			case acp.SessionUpdateCompactionUpdate:
				if u.Status.Or("") == acp.CompactionStatusInProgress {
					continue
				}
				status = u.Status.Or("")
				if want := runScoped(s, fmt.Sprintf("compact-%d", n)); string(u.CompactionID) != want || e.TurnID != "" {
					t.Fatalf("/compact %s: compaction %q in turn %q, want %q outside a turn", tc.args, u.CompactionID, e.TurnID, want)
				}
			case acp.SessionUpdateNotice:
				notices = append(notices, u.Title)
			}
		}
		if status != tc.wantStatus {
			t.Fatalf("/compact %s: status = %q, want %q", tc.args, status, tc.wantStatus)
		}
		if want := []string{tc.wantNotice}; tc.wantNotice == "" && len(notices) > 0 || tc.wantNotice != "" && !slices.Equal(notices, want) {
			t.Fatalf("/compact %s: notices = %q, want %q", tc.args, notices, tc.wantNotice)
		}
	}
}

func TestSteerEmitsUserMessageOnConsumption(t *testing.T) {
	dir := t.TempDir()
	script := `#!/bin/sh
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":"\([^"]*\)".*/\1/p')
  case "$line" in
    *'"type":"get_state"'*)
      printf '{"id":"%s","type":"response","command":"get_state","success":true,"data":{"sessionId":"sid-1","sessionFile":"/tmp/s.jsonl"}}\n' "$id"
      ;;
    *'"type":"get_commands"'*)
      printf '{"id":"%s","type":"response","command":"get_commands","success":true,"data":{"commands":[]}}\n' "$id"
      ;;
    *'"type":"prompt"'*)
      printf '{"id":"%s","type":"response","command":"prompt","success":true,"data":{"disposition":"started"}}\n' "$id"
      printf '{"type":"agent_start"}\n'
      printf '{"type":"turn_start"}\n'
      printf '{"type":"message_end","message":{"role":"user","content":[{"type":"text","text":"first"}]}}\n'
      ;;
    *'"type":"steer"'*)
      printf '{"id":"%s","type":"response","command":"steer","success":true}\n' "$id"
      sleep 0.15
      printf '{"type":"message_end","message":{"role":"user","content":[{"type":"text","text":"steer text"}]}}\n'
      printf '{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"done"}],"stopReason":"stop"}}\n'
      printf '{"type":"turn_end","message":{"role":"assistant","content":[{"type":"text","text":"done"}],"stopReason":"stop"},"toolResults":[]}\n'
      printf '{"type":"agent_settled","aborted":false}\n'
      ;;
  esac
done
`
	bin := filepath.Join(dir, "fakepi")
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	s, err := New(Config{Binary: bin, StateDir: t.TempDir()}).Start(ctx, agent.SessionSpec{SessionID: "ses_1", Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close(ctx)
	started(t, s)

	if _, err := s.Send(ctx, protocol.Input{Mode: protocol.ModePrompt, PromptRequest: protocol.Prompt("first", "p1")}); err != nil {
		t.Fatal(err)
	}
	collectUntil(t, s.Events(), agenttest.TurnStarted)

	if _, err := s.Send(ctx, protocol.Input{Mode: protocol.ModeSteer, PromptRequest: protocol.Prompt("steer text", "s1")}); err != nil {
		t.Fatal(err)
	}
	select {
	case e := <-s.Events():
		t.Fatalf("unexpected immediate event after steer: %+v", e)
	case <-time.After(50 * time.Millisecond):
	}
	evs := collectUntil(t, s.Events(), agenttest.TurnEnded)
	var userMsgs []string
	for _, e := range evs {
		if _, ok := e.Update.(acp.SessionUpdateUserMessage); ok {
			userMsgs = append(userMsgs, agenttest.ID(e.Update)+"="+agenttest.Text(e.Update))
		}
	}
	if want := []string{"s1=steer text"}; !slices.Equal(userMsgs, want) {
		t.Fatalf("steer user messages = %q, want %q", userMsgs, want)
	}
}

func TestSetConfigLiveModelAndThinking(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "rpc.log")
	script := `#!/bin/sh
level="max"
provider="magpie"
model="zai/glm-5.4"
while IFS= read -r line; do
  printf '%s\n' "$line" >> "` + logPath + `"
  id=$(printf '%s' "$line" | sed -n 's/.*"id":"\([^"]*\)".*/\1/p')
  case "$line" in
    *'"type":"get_state"'*)
      printf '{"id":"%s","type":"response","command":"get_state","success":true,"data":{"sessionId":"sid-1","sessionFile":"/tmp/s.jsonl","thinkingLevel":"%s","model":{"id":"%s","provider":"%s"}}}\n' "$id" "$level" "$model" "$provider"
      ;;
    *'"type":"get_commands"'*)
      printf '{"id":"%s","type":"response","command":"get_commands","success":true,"data":{"commands":[]}}\n' "$id"
      ;;
    *'"type":"get_available_models"'*)
      printf '{"id":"%s","type":"response","command":"get_available_models","success":true,"data":{"models":[{"provider":"magpie","id":"zai/glm-5.4"},{"provider":"openai","id":"gpt-5.4"}]}}\n' "$id"
      ;;
    *'"type":"set_model"'*)
      provider=$(printf '%s' "$line" | sed -n 's/.*"provider":"\([^"]*\)".*/\1/p')
      model=$(printf '%s' "$line" | sed -n 's/.*"modelId":"\([^"]*\)".*/\1/p')
      printf '{"id":"%s","type":"response","command":"set_model","success":true,"data":{"id":"%s","provider":"%s"}}\n' "$id" "$model" "$provider"
      ;;
    *'"type":"set_thinking_level"'*)
      level=$(printf '%s' "$line" | sed -n 's/.*"level":"\([^"]*\)".*/\1/p')
      printf '{"type":"thinking_level_changed","level":"%s"}\n' "$level"
      printf '{"id":"%s","type":"response","command":"set_thinking_level","success":true}\n' "$id"
      ;;
  esac
done
`
	bin := filepath.Join(dir, "fakepi")
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	s, err := New(Config{Binary: bin, StateDir: t.TempDir()}).Start(ctx, agent.SessionSpec{SessionID: "ses_1", Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close(ctx)
	started(t, s)

	cfg, ok := s.(agent.Configurable)
	if !ok {
		t.Fatal("pi session does not implement agent.Configurable")
	}

	// Switch model by id (resolved via get_available_models).
	got, err := cfg.SetConfig(ctx, "model", "gpt-5.4")
	if err != nil || got.Model != "gpt-5.4" || got.Effort != "max" {
		t.Fatalf("SetConfig(model, gpt-5.4) = %+v, %v", got, err)
	}
	// Unknown model fails with ErrInvalid.
	if _, err := cfg.SetConfig(ctx, "model", "nonexistent-model"); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("unknown model err = %v, want ErrInvalid", err)
	}
	// Switch thinking level to low.
	got, err = cfg.SetConfig(ctx, "effort", "low")
	if err != nil || got.Model != "gpt-5.4" || got.Effort != "low" {
		t.Fatalf("SetConfig(effort, low) = %+v, %v", got, err)
	}
	// Bogus thinking level fails with ErrInvalid instead of silently clamping.
	if _, err := cfg.SetConfig(ctx, "effort", "bogus"); !errors.Is(err, errs.ErrInvalid) {
		t.Fatalf("invalid effort err = %v, want ErrInvalid", err)
	}
	// Resetting model and effort with empty string restores recorded startup defaults.
	got, err = cfg.SetConfig(ctx, "model", "")
	if err != nil || got.Model != "zai/glm-5.4" {
		t.Fatalf("reset model = %+v, %v", got, err)
	}
	got, err = cfg.SetConfig(ctx, "effort", "")
	if err != nil || got.Effort != "max" {
		t.Fatalf("reset effort = %+v, %v", got, err)
	}
}

func TestSetConfigResetAfterExplicitStartReadsSettingsDefaults(t *testing.T) {
	dir := t.TempDir()
	agentDir := filepath.Join(dir, "pi-agent")
	if err := os.MkdirAll(agentDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(agentDir, "settings.json"),
		[]byte(`{"defaultProvider":"magpie","defaultModel":"zai/glm-5.4","defaultThinkingLevel":"high"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	script := `#!/bin/sh
level="low"
provider="openai"
model="gpt-5.4"
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":"\([^"]*\)".*/\1/p')
  case "$line" in
    *'"type":"get_state"'*)
      printf '{"id":"%s","type":"response","command":"get_state","success":true,"data":{"sessionId":"sid-1","sessionFile":"/tmp/s.jsonl","thinkingLevel":"%s","model":{"id":"%s","provider":"%s"}}}\n' "$id" "$level" "$model" "$provider"
      ;;
    *'"type":"get_commands"'*)
      printf '{"id":"%s","type":"response","command":"get_commands","success":true,"data":{"commands":[]}}\n' "$id"
      ;;
    *'"type":"set_model"'*)
      provider=$(printf '%s' "$line" | sed -n 's/.*"provider":"\([^"]*\)".*/\1/p')
      model=$(printf '%s' "$line" | sed -n 's/.*"modelId":"\([^"]*\)".*/\1/p')
      printf '{"id":"%s","type":"response","command":"set_model","success":true,"data":{"id":"%s","provider":"%s"}}\n' "$id" "$model" "$provider"
      ;;
    *'"type":"set_thinking_level"'*)
      level=$(printf '%s' "$line" | sed -n 's/.*"level":"\([^"]*\)".*/\1/p')
      printf '{"id":"%s","type":"response","command":"set_thinking_level","success":true}\n' "$id"
      ;;
  esac
done
`
	bin := filepath.Join(dir, "fakepi")
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	s, err := New(Config{Binary: bin, StateDir: t.TempDir()}).Start(ctx, agent.SessionSpec{
		SessionID: "ses_1",
		Dir:       dir,
		Model:     "gpt-5.4",
		Effort:    "low",
		Env:       map[string]string{"PI_CODING_AGENT_DIR": agentDir},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close(ctx)
	started(t, s)

	cfg := s.(agent.Configurable)
	got, err := cfg.SetConfig(ctx, "model", "")
	if err != nil || got.Model != "zai/glm-5.4" {
		t.Fatalf("reset model after explicit start = (%+v, %v), want zai/glm-5.4", got, err)
	}
	got, err = cfg.SetConfig(ctx, "effort", "")
	if err != nil || got.Effort != "high" {
		t.Fatalf("reset effort after explicit start = (%+v, %v), want high", got, err)
	}
}

func TestSessionNameFromStateAndEvent(t *testing.T) {
	dir := t.TempDir()
	script := `#!/bin/sh
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":"\([^"]*\)".*/\1/p')
  case "$line" in
    *'"type":"get_state"'*)
      printf '{"type":"response","id":"%s","command":"get_state","success":true,"data":{"sessionId":"pi_1","sessionFile":"/tmp/pi_1.jsonl","sessionName":"Existing Pi Name","thinkingLevel":"low"}}\n' "$id"
      ;;
    *'"type":"get_commands"'*)
      printf '{"type":"response","id":"%s","command":"get_commands","success":true,"data":{"commands":[]}}\n' "$id"
      ;;
    *'"type":"prompt"'*)
      printf '{"type":"response","id":"%s","command":"prompt","success":true,"data":{"disposition":"started"}}\n' "$id"
      printf '{"type":"agent_start"}\n'
      printf '{"type":"session_info_changed","name":"Updated Pi Name"}\n'
      printf '{"type":"agent_settled","aborted":false}\n'
      ;;
  esac
done
`
	bin := filepath.Join(dir, "fakepi")
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	s, err := New(Config{Binary: bin, StateDir: t.TempDir()}).Start(ctx, agent.SessionSpec{SessionID: "ses_pi", Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close(ctx)

	var titles []string
	for len(titles) < 1 {
		select {
		case e := <-s.Events():
			if u, ok := e.Update.(acp.SessionUpdateSessionInfoUpdate); ok {
				titles = append(titles, u.Title.Or(""))
			}
		case <-ctx.Done():
			t.Fatal("timed out waiting for startup sessionName")
		}
	}
	if _, err := s.Send(ctx, protocol.Input{Mode: protocol.ModePrompt, PromptRequest: protocol.Prompt("work", "in_1")}); err != nil {
		t.Fatal(err)
	}
	for {
		select {
		case e := <-s.Events():
			if u, ok := e.Update.(acp.SessionUpdateSessionInfoUpdate); ok {
				titles = append(titles, u.Title.Or(""))
			}
			if agenttest.TurnEnded(e) {
				if want := []string{"Existing Pi Name", "Updated Pi Name"}; !slices.Equal(titles, want) {
					t.Fatalf("titles = %q, want %q", titles, want)
				}
				return
			}
		case <-ctx.Done():
			t.Fatal("timed out waiting for pi turn end")
		}
	}
}
