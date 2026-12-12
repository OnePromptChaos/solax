package pi

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/austiecodes/solax/internal/agent"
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

	evs := collectUntil(t, s.Events(), func(e protocol.Event) bool { return e.Type() == protocol.SessionStarted })
	started := evs[len(evs)-1]
	if got := len(started.Session().Commands); got != 9 {
		t.Fatalf("started commands = %+v, want 9 (2 builtin + 2 discovered + 5 terminal)", started.Session().Commands)
	}

	acc, err := s.Send(ctx, protocol.Input{Mode: protocol.ModeCommand, PromptRequest: protocol.Prompt("/clear", "c1")})
	if err != nil || !acc.Handled {
		t.Fatalf("/clear alias = (%+v, %v), want handled", acc, err)
	}
	evs = collectUntil(t, s.Events(), func(e protocol.Event) bool { return e.Type() == protocol.CommandCompleted })
	var sawReset bool
	for _, e := range evs {
		if e.Type() == protocol.SessionReset && e.Session() != nil && e.Session().Ref.NativeID == "sid-2" && e.Session().Ref.Path == "/tmp/sid-2.jsonl" {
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
	evs = collectUntil(t, s.Events(), func(e protocol.Event) bool { return e.Type() == protocol.CommandCompleted })
	var sawUnsup bool
	for _, e := range evs {
		if e.Type() == protocol.NoticeEmitted && e.Notice().Code == "command_unsupported" {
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
	evs = collectUntil(t, s.Events(), func(e protocol.Event) bool { return e.Type() == protocol.CommandCompleted })
	var sawCompact, sawTurn bool
	for _, e := range evs {
		if e.Type() == protocol.TurnStarted {
			sawTurn = true
		}
		if e.Type() == protocol.ItemCompleted && e.Item() != nil && e.Item().Kind == protocol.ItemCompaction {
			sawCompact = true
		}
	}
	if !sawCompact || sawTurn {
		t.Fatalf("after /compact: sawCompact=%v sawTurn=%v evs=%+v", sawCompact, sawTurn, evs)
	}

	acc, err = s.Send(ctx, protocol.Input{Mode: protocol.ModeCommand, Reminders: []string{"ignored"}, PromptRequest: protocol.Prompt("/think-full", "c3")})
	if err != nil || !acc.Handled {
		t.Fatalf("/think-full = (%+v, %v), want handled", acc, err)
	}
	evs = collectUntil(t, s.Events(), func(e protocol.Event) bool { return e.Type() == protocol.CommandCompleted })
	var sawNotify bool
	for _, e := range evs {
		if e.Type() == protocol.NoticeEmitted && e.Notice() != nil && e.Notice().Message == "Thinking: full text" && e.Notice().Level == "info" {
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
	evs = collectUntil(t, s.Events(), func(e protocol.Event) bool { return e.Type() == protocol.TurnCompleted })
	if evs[len(evs)-1].Turn().Status != protocol.TurnOK {
		t.Fatalf("skill turn = %+v", evs[len(evs)-1].Turn())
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
	spec := agent.SessionSpec{SessionID: "ses_1", Dir: t.TempDir(), Effort: "high", Resume: &protocol.SessionRef{Kind: protocol.KindPi, Path: "/old/s.jsonl"}}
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
	for _, want := range []string{"--session-dir " + state, "--session /old/s.jsonl", "--thinking high"} {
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
	collectUntil(t, s.Events(), func(e protocol.Event) bool { return e.Type() == protocol.SessionStarted })

	if _, err := s.Send(ctx, protocol.Input{Mode: protocol.ModePrompt, PromptRequest: protocol.Prompt("hi", "p1")}); err != nil {
		t.Fatal(err)
	}
	evs := collectUntil(t, s.Events(), func(e protocol.Event) bool { return e.Type() == protocol.TurnCompleted })
	turn := runScoped(s, "turn-1")
	want := []step{
		{protocol.ItemCompleted, "", "p1", string(protocol.StatusCompleted)},
		{protocol.TurnStarted, turn, "", string(protocol.CauseInput)},
		{protocol.ItemStarted, turn, turn + ":m1:0", string(protocol.StatusInProgress)},
		{protocol.ItemDelta, turn, "", ""},
		{protocol.ItemStarted, turn, turn + ":m1:1", string(protocol.StatusInProgress)},
		{protocol.ItemDelta, turn, "", ""},
		{protocol.ItemCompleted, turn, turn + ":m1:0", string(protocol.StatusCompleted)},
		{protocol.ItemCompleted, turn, turn + ":m1:1", string(protocol.StatusCompleted)},
		{protocol.TurnCompleted, turn, "", string(protocol.TurnOK)},
	}
	if got := steps(evs); !slices.Equal(got, want) {
		t.Fatalf("events = %+v, want %+v", got, want)
	}
	if a := evs[len(evs)-1].Turn().Answer; a == nil || *a != "done" {
		t.Fatalf("turn answer = %v, want %q", a, "done")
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
		collectUntil(t, s.Events(), func(e protocol.Event) bool { return e.Type() == protocol.SessionStarted })
		if _, err := s.Send(ctx, protocol.Input{Mode: protocol.ModePrompt, PromptRequest: protocol.Prompt("hi", fmt.Sprintf("p%d", run))}); err != nil {
			t.Fatal(err)
		}
		for _, e := range collectUntil(t, s.Events(), func(e protocol.Event) bool { return e.Type() == protocol.TurnCompleted }) {
			ids := []string{e.TurnID}
			if e.Item() != nil {
				ids = append(ids, e.Item().ID)
			}
			for _, id := range ids {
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
	collectUntil(t, s.Events(), func(e protocol.Event) bool { return e.Type() == protocol.SessionStarted })

	if _, err := s.Send(ctx, protocol.Input{Mode: protocol.ModePrompt, PromptRequest: protocol.Prompt("compact then refuse", "p1")}); err == nil {
		t.Fatal("Send succeeded, want the prompt error")
	}
	evs := collectUntil(t, s.Events(), func(e protocol.Event) bool { return e.Type() == protocol.TurnCompleted })
	turn := runScoped(s, "turn-1")
	want := []step{
		{protocol.ItemCompleted, "", "p1", string(protocol.StatusCompleted)},
		{protocol.TurnStarted, turn, "", string(protocol.CauseInput)},
		{protocol.ItemStarted, turn, turn + ":compact-1", string(protocol.StatusInProgress)},
		{protocol.ItemCompleted, turn, turn + ":compact-1", string(protocol.StatusCompleted)},
		{protocol.TurnCompleted, turn, "", string(protocol.TurnFailed)},
	}
	if got := steps(evs); !slices.Equal(got, want) {
		t.Fatalf("events = %+v, want %+v", got, want)
	}

	if _, err := s.Send(ctx, protocol.Input{Mode: protocol.ModePrompt, PromptRequest: protocol.Prompt("hello", "p2")}); err != nil {
		t.Fatal(err)
	}
	evs = collectUntil(t, s.Events(), func(e protocol.Event) bool { return e.Type() == protocol.TurnCompleted })
	i := slices.IndexFunc(evs, func(e protocol.Event) bool { return e.Type() == protocol.TurnStarted })
	if i < 0 || evs[i].TurnID != runScoped(s, "turn-2") || evs[i].Turn().Cause != protocol.CauseInput || evs[len(evs)-1].Turn().Status != protocol.TurnOK {
		t.Fatalf("next prompt events = %+v, want turn-2 started by the input and completed", evs)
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
	collectUntil(t, s.Events(), func(e protocol.Event) bool { return e.Type() == protocol.SessionStarted })

	n := 0
	for _, tc := range []struct {
		args       string
		wantStatus protocol.ItemStatus
		wantNotice string
	}{
		{"abort", protocol.StatusInterrupted, ""},
		{"fail", protocol.StatusFailed, ""},
		{"refuse", "", "Unknown command: compact"},
		{"keep auth", protocol.StatusCompleted, ""},
	} {
		acc, err := s.Send(ctx, protocol.Input{Mode: protocol.ModeCommand, PromptRequest: protocol.Prompt("/compact "+tc.args, "c-"+tc.args)})
		if err != nil || acc.Handled {
			t.Fatalf("/compact %s = (%+v, %v), want async non-handled", tc.args, acc, err)
		}
		if tc.wantStatus != "" {
			n++
		}
		evs := collectUntil(t, s.Events(), func(e protocol.Event) bool { return e.Type() == protocol.CommandCompleted })
		var status protocol.ItemStatus
		var notices []string
		for _, e := range evs {
			switch {
			case e.Type() == protocol.TurnStarted:
				t.Fatalf("/compact %s opened a turn: %+v", tc.args, evs)
			case e.Type() == protocol.ItemCompleted && e.Item().Kind == protocol.ItemCompaction:
				status = e.Item().Status
				if want := runScoped(s, fmt.Sprintf("compact-%d", n)); e.Item().ID != want || e.TurnID != "" {
					t.Fatalf("/compact %s: item %q in turn %q, want %q outside a turn", tc.args, e.Item().ID, e.TurnID, want)
				}
			case e.Type() == protocol.NoticeEmitted:
				notices = append(notices, e.Notice().Message)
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
	collectUntil(t, s.Events(), func(e protocol.Event) bool { return e.Type() == protocol.SessionStarted })

	if _, err := s.Send(ctx, protocol.Input{Mode: protocol.ModePrompt, PromptRequest: protocol.Prompt("first", "p1")}); err != nil {
		t.Fatal(err)
	}
	collectUntil(t, s.Events(), func(e protocol.Event) bool { return e.Type() == protocol.TurnStarted })

	if _, err := s.Send(ctx, protocol.Input{Mode: protocol.ModeSteer, PromptRequest: protocol.Prompt("steer text", "s1")}); err != nil {
		t.Fatal(err)
	}
	select {
	case e := <-s.Events():
		t.Fatalf("unexpected immediate event after steer: %+v", e)
	case <-time.After(50 * time.Millisecond):
	}
	evs := collectUntil(t, s.Events(), func(e protocol.Event) bool { return e.Type() == protocol.TurnCompleted })
	var userMsgs []protocol.Item
	for _, e := range evs {
		if e.Type() == protocol.ItemCompleted && e.Item() != nil && e.Item().Kind == protocol.ItemUserMessage {
			userMsgs = append(userMsgs, *e.Item())
		}
	}
	if len(userMsgs) != 1 || userMsgs[0].ID != "s1" || userMsgs[0].Text != "steer text" {
		t.Fatalf("steer user messages = %+v, want single s1", userMsgs)
	}
}
