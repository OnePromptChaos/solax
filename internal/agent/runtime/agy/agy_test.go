package agy

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/austiecodes/solax/internal/agent"
	"github.com/austiecodes/solax/internal/agent/agenttest"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/protocol"
)

func fakeAgy(t *testing.T) (bin, argsFile string) {
	t.Helper()
	dir := t.TempDir()
	argsFile = filepath.Join(dir, "args.txt")
	script := `#!/bin/sh
if [ "$1" = "--version" ]; then
  echo "1.5.25"
  exit 0
fi
echo "$@" >> "` + argsFile + `"
turn=0
while IFS= read -r line; do
  turn=$((turn + 1))
  if [ "$turn" -eq 1 ]; then
    printf '%s\n' '{"event":"init","conversation_id":"conv-fake","init":{"cwd":"/tmp","permission_mode":"always-proceed"}}'
  fi
  printf '%s\n' '{"event":"step_update","step_update":{"conversation_id":"conv-fake","step_index":0,"state":"DONE","step_type":"user_input"}}'
  printf '%s\n' '{"event":"step_update","step_update":{"conversation_id":"conv-fake","step_index":1,"state":"DONE","step_type":"agent_response","text_delta":"ok-'"$turn"'\n"}}'
  printf '%s\n' '{"event":"result","result":{"conversation_id":"conv-fake","status":"SUCCESS","response":"ok-'"$turn"'\n","num_turns":'"$turn"'}}'
done
`
	bin = filepath.Join(dir, "agy")
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin, argsFile
}

func TestSessionEndToEndAndReset(t *testing.T) {
	bin, argsFile := fakeAgy(t)
	rt := New(Config{Binary: bin, StateDir: t.TempDir()})
	probe, err := rt.Probe(context.Background())
	if err != nil || !probe.OK || probe.Version != "1.5.25" {
		t.Fatalf("probe = %+v, %v", probe, err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	sess, err := rt.Start(ctx, agent.SessionSpec{
		SessionID:    "ses_agy_1",
		Dir:          t.TempDir(),
		Model:        "gemini-4-carbon-medium",
		Instructions: "Follow Solax worker rules.",
	})
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close(ctx)

	if _, err := sess.Send(ctx, protocol.Input{Mode: protocol.ModePrompt, PromptRequest: protocol.Prompt("hello", "r1")}); err != nil {
		t.Fatal(err)
	}
	var firstAnswer string
	for firstAnswer == "" {
		select {
		case <-ctx.Done():
			t.Fatal("timed out waiting for turn")
		case e := <-sess.Events():
			if end, ok := agenttest.End(e).(acp.IdleStateUpdateEndTurn); ok {
				firstAnswer, _ = protocol.Answer(end)
			}
		}
	}
	if firstAnswer != "ok-1" {
		t.Fatalf("firstAnswer = %q, want ok-1", firstAnswer)
	}
	if got := sess.Ref(); got.Kind != protocol.KindAgy || got.NativeID != "conv-fake" {
		t.Fatalf("ref = %+v", got)
	}

	acc, err := sess.Send(ctx, protocol.Input{Mode: protocol.ModeCommand, PromptRequest: protocol.Prompt("/model", "")})
	if err != nil || !acc.Handled {
		t.Fatalf("/model = %+v, %v", acc, err)
	}

	acc, err = sess.Send(ctx, protocol.Input{Mode: protocol.ModeCommand, PromptRequest: protocol.Prompt("/clear", "")})
	if err != nil || !acc.Handled {
		t.Fatalf("/clear = %+v, %v", acc, err)
	}

	b, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatal(err)
	}
	args := string(b)
	for _, want := range []string{"--input-format stream-json", "--output-format stream-json", "--dangerously-skip-permissions", "--add-dir"} {
		if !strings.Contains(args, want) {
			t.Errorf("args %q missing %q", args, want)
		}
	}
	if strings.Contains(args, "--agent ") {
		t.Errorf("args %q should not pass --agent", args)
	}
}

func TestInterruptResultThenExitKeepsSession(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "agy")
	script := `#!/bin/sh
trap 'printf "%s\n" "{\"event\":\"result\",\"result\":{\"status\":\"CANCELED\"}}"; exit 0' INT
IFS= read -r line
printf '%s\n' '{"event":"step_update","step_update":{"conversation_id":"conv-interrupt","step_index":0,"state":"DONE","step_type":"user_input"}}'
while :; do sleep 1; done
`
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	raw, err := New(Config{Binary: path}).Start(ctx, agent.SessionSpec{SessionID: "ses_interrupt", Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close(ctx)
	s := raw.(*session)
	send := func(mode protocol.InputMode, text string) {
		t.Helper()
		if _, err := s.Send(ctx, protocol.Input{Mode: mode, PromptRequest: protocol.Prompt(text, "")}); err != nil {
			t.Fatal(err)
		}
	}
	exited := agenttest.Tagged(protocol.LifecycleExited)
	wait := func(what string, match func(protocol.Event) bool) protocol.Event {
		t.Helper()
		for {
			select {
			case <-ctx.Done():
				t.Fatalf("missing event: %s", what)
			case ev, ok := <-s.Events():
				if !ok {
					t.Fatalf("events closed before %s", what)
				}
				if match(ev) {
					return ev
				}
				if exited(ev) {
					t.Fatalf("session exited before %s", what)
				}
			}
		}
	}
	send(protocol.ModePrompt, "first")
	if ev := wait("turn start", agenttest.TurnStarted); s.dec.Run == "" || ev.TurnID != agent.RunScoped(s.dec.Run, "turn-1") {
		t.Fatalf("turn ID = %q, want turn-1 in run %q", ev.TurnID, s.dec.Run)
	}
	send(protocol.ModeInterrupt, "")
	ev := wait("turn end", agenttest.TurnEnded)
	if _, ok := agenttest.End(ev).(acp.IdleStateUpdateCancelled); !ok {
		t.Fatalf("turn end = %+v, want cancelled", ev)
	}
	for {
		s.mu.Lock()
		done := s.p == nil
		alive := !s.closing
		s.mu.Unlock()
		if !alive {
			t.Fatal("interrupt closed the session")
		}
		if done {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("process was not reaped")
		case <-time.After(10 * time.Millisecond):
		}
	}
	if err := s.Close(ctx); err != nil {
		t.Fatal(err)
	}
	wait("exit", exited)
	select {
	case _, ok := <-s.Events():
		if ok {
			t.Fatal("unclosed event stream")
		}
	case <-ctx.Done():
		t.Fatal("event stream did not close")
	}
	if _, err := s.Send(ctx, protocol.Input{Mode: protocol.ModePrompt, PromptRequest: protocol.Prompt("no restart", "")}); err == nil {
		t.Fatal("closed session accepted input")
	}
}

func TestResetProcessDiscardsUnconsumedInput(t *testing.T) {
	d := NewDecoder()
	d.NoteInput("old", "old")
	d.ResetProcess()
	if d.Busy() {
		t.Fatal("reset decoder retained old input")
	}
	d.NoteInput("new", "new")
	evs, err := d.Decode([]byte(`{"event":"step_update","step_update":{"step_index":0,"state":"DONE","step_type":"user_input"}}`))
	if err != nil {
		t.Fatal(err)
	}
	for _, ev := range evs {
		if u, ok := ev.Update.(acp.SessionUpdateUserMessage); ok && u.MessageID == "new" {
			return
		}
	}
	t.Fatalf("no new input event: %+v", evs)
}

func TestImageInputIsRejected(t *testing.T) {
	s := &session{}
	if _, err := s.Send(context.Background(), protocol.Input{Mode: protocol.ModePrompt, PromptRequest: protocol.Prompt("", "", acp.ContentBlockImage{MIMEType: "image/png", Data: "sample"})}); err == nil {
		t.Fatal("image input was accepted")
	}
}

func TestBuildArgsIncludesEffortAndSetConfigRespawns(t *testing.T) {
	args, err := buildArgs(agent.SessionSpec{Model: "gemini-3-pro", Effort: "high"}, "", "conv-1")
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(args, " ")
	for _, want := range []string{"--conversation conv-1", "--model gemini-3-pro", "--effort high"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("args = %q, want %q", joined, want)
		}
	}

	bin, argsLog := fakeAgy(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	sess, err := New(Config{Binary: bin, StateDir: t.TempDir()}).Start(ctx, agent.SessionSpec{
		SessionID: "ses_agy", Dir: t.TempDir(), Model: "m1", Effort: "low",
	})
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close(ctx)

	waitTurnEnd := func(failOnExit bool) {
		t.Helper()
		for {
			select {
			case <-ctx.Done():
				t.Fatalf("timed out waiting for turn end")
			case ev, ok := <-sess.Events():
				if !ok {
					t.Fatalf("events closed before turn end")
				}
				if failOnExit {
					if l, ok := protocol.LifecycleOf(ev.Update); ok && l.Kind == protocol.LifecycleExited {
						t.Fatal("SetConfig unexpectedly emitted LifecycleExited")
					}
				}
				if agenttest.TurnEnded(ev) {
					return
				}
			}
		}
	}

	// Run one turn to capture native conversation ID "conv-fake".
	if _, err := sess.Send(ctx, protocol.Input{Mode: protocol.ModePrompt, PromptRequest: protocol.Prompt("first", "in_1")}); err != nil {
		t.Fatal(err)
	}
	waitTurnEnd(false)

	// Change model and effort while idle; next turn respawns with --conversation conv-fake and new flags.
	cfg := sess.(agent.Configurable)
	if got, err := cfg.SetConfig(ctx, "model", "m2"); err != nil || got.Model != "m2" || got.Effort != "low" {
		t.Fatalf("SetConfig(model) = %+v, %v", got, err)
	}
	if got, err := cfg.SetConfig(ctx, "effort", "high"); err != nil || got.Model != "m2" || got.Effort != "high" {
		t.Fatalf("SetConfig(effort) = %+v, %v", got, err)
	}
	if _, err := sess.Send(ctx, protocol.Input{Mode: protocol.ModePrompt, PromptRequest: protocol.Prompt("second", "in_2")}); err != nil {
		t.Fatal(err)
	}
	waitTurnEnd(true)

	raw, err := os.ReadFile(argsLog)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) != 2 {
		t.Fatalf("spawn count = %d (%q), want 2", len(lines), string(raw))
	}
	if !strings.Contains(lines[0], "--model m1") || !strings.Contains(lines[0], "--effort low") {
		t.Fatalf("first spawn args = %q", lines[0])
	}
	if !strings.Contains(lines[1], "--conversation conv-fake") || !strings.Contains(lines[1], "--model m2") || !strings.Contains(lines[1], "--effort high") {
		t.Fatalf("second spawn args = %q", lines[1])
	}
}

func TestAgyConversationSummariesDBLookupAndRetry(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "conversation_summaries.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE conversation_summaries (conversation_id TEXT PRIMARY KEY, title TEXT NOT NULL DEFAULT '')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO conversation_summaries (conversation_id, title) VALUES ('conv-fake', '')`); err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	// Verify read-only query returns empty when untitled, and title once populated.
	if got, err := queryConversationTitleDB(t.Context(), dbPath, "conv-fake"); err != nil || got != "" {
		t.Fatalf("initial DB lookup = (%q, %v), want empty", got, err)
	}

	var calls atomic.Int32
	bin, _ := fakeAgy(t)
	rt := New(Config{
		Binary:           bin,
		StateDir:         t.TempDir(),
		TitleRetryDelays: []time.Duration{0, 25 * time.Millisecond},
		TitleLookup: func(ctx context.Context, conversationID string) (string, error) {
			if calls.Add(1) == 2 {
				_, _ = db.Exec(`UPDATE conversation_summaries SET title = 'Auto Agy DB Title' WHERE conversation_id = ?`, conversationID)
			}
			return queryConversationTitleDB(ctx, dbPath, conversationID)
		},
	})

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	sess, err := rt.Start(ctx, agent.SessionSpec{SessionID: "ses_agy_title", Dir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close(ctx)

	if _, err := sess.Send(ctx, protocol.Input{Mode: protocol.ModePrompt, PromptRequest: protocol.Prompt("explain architecture", "in_1")}); err != nil {
		t.Fatal(err)
	}

	var gotTitle string
	for gotTitle == "" {
		select {
		case e := <-sess.Events():
			if u, ok := e.Update.(acp.SessionUpdateSessionInfoUpdate); ok {
				gotTitle = u.Title.Or("")
			}
		case <-ctx.Done():
			t.Fatal("timed out waiting for agy async DB title sync")
		}
	}
	if gotTitle != "Auto Agy DB Title" {
		t.Fatalf("gotTitle = %q, want %q", gotTitle, "Auto Agy DB Title")
	}
}

func TestAgyTitleLookupResetGenerationGuard(t *testing.T) {
	started := make(chan struct{}, 1)
	releaseOld := make(chan struct{})
	var lookupCount atomic.Int32

	bin, _ := fakeAgy(t)
	rt := New(Config{
		Binary:           bin,
		StateDir:         t.TempDir(),
		TitleRetryDelays: []time.Duration{0},
		TitleLookup: func(ctx context.Context, conversationID string) (string, error) {
			if lookupCount.Add(1) == 1 {
				started <- struct{}{}
				<-releaseOld
				return "Stale Pre-Reset Title", nil
			}
			return "Post-Reset Title", nil
		},
	})

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	sess, err := rt.Start(ctx, agent.SessionSpec{SessionID: "ses_agy_reset_gen", Dir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close(ctx)

	if _, err := sess.Send(ctx, protocol.Input{Mode: protocol.ModePrompt, PromptRequest: protocol.Prompt("first", "in_1")}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("timed out waiting for first lookup to start")
	}

	// Reset while the first lookup is still unwinding, then start a new turn.
	if _, err := sess.Send(ctx, protocol.Input{Mode: protocol.ModeCommand, PromptRequest: protocol.Prompt("/clear", "in_2")}); err != nil {
		t.Fatal(err)
	}
	close(releaseOld)

	if _, err := sess.Send(ctx, protocol.Input{Mode: protocol.ModePrompt, PromptRequest: protocol.Prompt("second", "in_3")}); err != nil {
		t.Fatal(err)
	}

	var titles []string
	for len(titles) < 1 {
		select {
		case e := <-sess.Events():
			if u, ok := e.Update.(acp.SessionUpdateSessionInfoUpdate); ok {
				titles = append(titles, u.Title.Or(""))
			}
		case <-ctx.Done():
			t.Fatalf("timed out waiting for post-reset title (got %v)", titles)
		}
	}
	if len(titles) != 1 || titles[0] != "Post-Reset Title" {
		t.Fatalf("titles = %q, want [Post-Reset Title]", titles)
	}
}
