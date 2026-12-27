package agy

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/austiecodes/solax/internal/agent"
	"github.com/austiecodes/solax/internal/agent/agenttest"
	"github.com/austiecodes/solax/internal/agent/proc"
	"github.com/austiecodes/solax/internal/errs"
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
if [ "$1" = "acp" ] || [ "$1" = "models" ]; then
  exit 1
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

func fakeAgyWithStdin(t *testing.T) (bin, argsFile, stdinFile string) {
	t.Helper()
	dir := t.TempDir()
	argsFile = filepath.Join(dir, "args.txt")
	stdinFile = filepath.Join(dir, "stdin.jsonl")
	script := `#!/bin/sh
if [ "$1" = "--version" ]; then
  echo "1.5.25"
  exit 0
fi
if [ "$1" = "acp" ] || [ "$1" = "models" ]; then
  exit 1
fi
echo "$@" >> "` + argsFile + `"
turn=0
while IFS= read -r line; do
  printf '%s\n' "$line" >> "` + stdinFile + `"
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
	return bin, argsFile, stdinFile
}

type recordedUserMessage struct {
	Event   string `json:"event"`
	Message struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	} `json:"message"`
}

func TestImagePromptsStageAttachmentsAndCleanTempDir(t *testing.T) {
	bin, argsFile, stdinFile := fakeAgyWithStdin(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	raw, err := New(Config{Binary: bin}).Start(ctx, agent.SessionSpec{
		SessionID: "ses_agy_img",
		Dir:       t.TempDir(),
	})
	if err != nil {
		t.Fatal(err)
	}
	s := raw.(*session)
	addDir := s.roleDir
	if addDir == "" || s.tempDir == "" || !filepath.IsAbs(addDir) || addDir != canonicalPath(addDir) {
		t.Fatalf("roleDir=%q tempDir=%q, want canonical abs temp dir", s.roleDir, s.tempDir)
	}

	waitTurnEnd := func() {
		t.Helper()
		for {
			select {
			case <-ctx.Done():
				t.Fatal("timed out waiting for turn end")
			case ev, ok := <-s.Events():
				if !ok {
					t.Fatal("events closed before turn end")
				}
				if agenttest.TurnEnded(ev) {
					return
				}
			}
		}
	}

	pngBytes := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 1, 2, 3}
	jpgBytes := []byte{0xff, 0xd8, 0xff, 0xe0, 4, 5, 6}
	webpBytes := []byte{'R', 'I', 'F', 'F', 0, 0, 0, 0, 'W', 'E', 'B', 'P'}

	if _, err := s.Send(ctx, protocol.Input{
		Mode: protocol.ModePrompt,
		PromptRequest: protocol.Prompt("describe screenshot", "turn_1", acp.ContentBlockImage{
			MIMEType: "image/png",
			Data:     base64.StdEncoding.EncodeToString(pngBytes),
		}),
	}); err != nil {
		t.Fatal(err)
	}
	waitTurnEnd()

	if _, err := s.Send(ctx, protocol.Input{
		Mode: protocol.ModePrompt,
		PromptRequest: protocol.Prompt("", "../unsafe/ref:2",
			acp.ContentBlockImage{MIMEType: "image/jpeg", Data: base64.StdEncoding.EncodeToString(jpgBytes)},
			acp.ContentBlockImage{MIMEType: "image/webp", Data: base64.StdEncoding.EncodeToString(webpBytes)},
		),
	}); err != nil {
		t.Fatal(err)
	}
	waitTurnEnd()

	collidingBytes := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 9, 9}
	if _, err := s.Send(ctx, protocol.Input{
		Mode: protocol.ModePrompt,
		PromptRequest: protocol.Prompt("colliding ref", "../unsafe:ref/2",
			acp.ContentBlockImage{MIMEType: "image/png", Data: base64.StdEncoding.EncodeToString(collidingBytes)},
		),
	}); err != nil {
		t.Fatal(err)
	}
	waitTurnEnd()

	argsRaw, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(argsRaw), "--add-dir "+addDir) {
		t.Fatalf("args = %q, want --add-dir %s", string(argsRaw), addDir)
	}

	attachDir := filepath.Join(addDir, "attachments")
	dirInfo, err := os.Stat(attachDir)
	if err != nil {
		t.Fatal(err)
	}
	if got := dirInfo.Mode().Perm(); got != 0o700 {
		t.Fatalf("attachments dir perm = %o, want 700", got)
	}

	wantPaths := []struct {
		path string
		data []byte
	}{
		{filepath.Join(attachDir, "image-1-turn_1-1.png"), pngBytes},
		{filepath.Join(attachDir, "image-2-unsafe_ref_2-1.jpg"), jpgBytes},
		{filepath.Join(attachDir, "image-2-unsafe_ref_2-2.webp"), webpBytes},
		{filepath.Join(attachDir, "image-3-unsafe_ref_2-1.png"), collidingBytes},
	}
	for _, wp := range wantPaths {
		info, err := os.Stat(wp.path)
		if err != nil {
			t.Fatalf("stat %s: %v", wp.path, err)
		}
		if got := info.Mode().Perm(); got != 0o600 {
			t.Fatalf("%s perm = %o, want 600", wp.path, got)
		}
		gotBytes, err := os.ReadFile(wp.path)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(gotBytes, wp.data) {
			t.Fatalf("%s bytes = %x, want %x", wp.path, gotBytes, wp.data)
		}
	}

	stdinRaw, err := os.ReadFile(stdinFile)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(stdinRaw)), "\n")
	if len(lines) != 3 {
		t.Fatalf("stdin lines = %d, want 3: %q", len(lines), string(stdinRaw))
	}

	var msg1, msg2, msg3 recordedUserMessage
	if err := json.Unmarshal([]byte(lines[0]), &msg1); err != nil {
		t.Fatal(err)
	}
	if msg1.Event != "user" || len(msg1.Message.Content) != 2 {
		t.Fatalf("msg1 = %+v", msg1)
	}
	if msg1.Message.Content[0].Type != "text" || msg1.Message.Content[0].Text != "describe screenshot" {
		t.Fatalf("msg1 content[0] = %+v", msg1.Message.Content[0])
	}
	if msg1.Message.Content[1].Type != "text" || !strings.Contains(msg1.Message.Content[1].Text, wantPaths[0].path) {
		t.Fatalf("msg1 content[1] = %+v, want path %q", msg1.Message.Content[1], wantPaths[0].path)
	}

	if err := json.Unmarshal([]byte(lines[1]), &msg2); err != nil {
		t.Fatal(err)
	}
	if msg2.Event != "user" || len(msg2.Message.Content) != 1 {
		t.Fatalf("image-only msg2 = %+v, want single text attachment block", msg2)
	}
	if msg2.Message.Content[0].Type != "text" ||
		!strings.Contains(msg2.Message.Content[0].Text, wantPaths[1].path) ||
		!strings.Contains(msg2.Message.Content[0].Text, wantPaths[2].path) {
		t.Fatalf("msg2 content[0] = %+v, want paths %q and %q", msg2.Message.Content[0], wantPaths[1].path, wantPaths[2].path)
	}

	if err := json.Unmarshal([]byte(lines[2]), &msg3); err != nil {
		t.Fatal(err)
	}
	if msg3.Event != "user" || len(msg3.Message.Content) != 2 || !strings.Contains(msg3.Message.Content[1].Text, wantPaths[3].path) {
		t.Fatalf("colliding-ref msg3 = %+v, want path %q", msg3, wantPaths[3].path)
	}

	if acc, err := s.Send(ctx, protocol.Input{Mode: protocol.ModeCommand, PromptRequest: protocol.Prompt("/clear", "clr_1")}); err != nil || !acc.Handled {
		t.Fatalf("/clear = %+v, %v", acc, err)
	}
	if _, err := os.Stat(attachDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("attachments dir after /clear: err = %v, want ErrNotExist", err)
	}

	if _, err := s.Send(ctx, protocol.Input{
		Mode: protocol.ModePrompt,
		PromptRequest: protocol.Prompt("after clear", "turn_3", acp.ContentBlockImage{
			MIMEType: "image/gif",
			Data:     base64.StdEncoding.EncodeToString([]byte("GIF89a")),
		}),
	}); err != nil {
		t.Fatal(err)
	}
	waitTurnEnd()
	afterClearPath := filepath.Join(attachDir, "image-5-turn_3-1.gif")
	if gotBytes, err := os.ReadFile(afterClearPath); err != nil || string(gotBytes) != "GIF89a" {
		t.Fatalf("post-clear attachment %s = %q, %v", afterClearPath, string(gotBytes), err)
	}

	if err := s.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(addDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("temp dir after Close: err = %v, want ErrNotExist", err)
	}
}

func TestNaturalProcessExitCleansTempDir(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "agy-oneshot")
	script := `#!/bin/sh
IFS= read -r line
printf '%s\n' '{"event":"step_update","step_update":{"conversation_id":"conv-exit","step_index":0,"state":"DONE","step_type":"user_input"}}'
printf '%s\n' '{"event":"result","result":{"conversation_id":"conv-exit","status":"SUCCESS","response":"bye"}}'
exit 0
`
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	raw, err := New(Config{Binary: bin}).Start(ctx, agent.SessionSpec{SessionID: "ses_exit_cleanup", Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	s := raw.(*session)
	tempDir := s.tempDir
	if tempDir == "" {
		t.Fatal("expected tempDir when StateDir is empty")
	}
	if _, err := s.Send(ctx, protocol.Input{Mode: protocol.ModePrompt, PromptRequest: protocol.Prompt("bye", "r1")}); err != nil {
		t.Fatal(err)
	}
	for {
		select {
		case <-ctx.Done():
			t.Fatal("timed out waiting for natural process exit")
		case _, ok := <-s.Events():
			if !ok {
				goto exited
			}
		}
	}
exited:
	if _, err := os.Stat(tempDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("temp dir after natural exit: err = %v, want ErrNotExist", err)
	}
	if err := s.Close(ctx); err != nil {
		t.Fatalf("Close after natural exit: %v", err)
	}
}

func TestImagePromptsRejectInvalidWithoutStrayFiles(t *testing.T) {
	bin, _, stdinFile := fakeAgyWithStdin(t)
	stateDir := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	raw, err := New(Config{Binary: bin, StateDir: stateDir}).Start(ctx, agent.SessionSpec{
		SessionID: "ses_agy_invalid_img",
		Dir:       t.TempDir(),
	})
	if err != nil {
		t.Fatal(err)
	}
	defer raw.Close(ctx)
	s := raw.(*session)

	validImg := acp.ContentBlockImage{MIMEType: "image/png", Data: base64.StdEncoding.EncodeToString([]byte("png"))}
	cases := []struct {
		name   string
		images []acp.ContentBlockImage
	}{
		{"disallowed mime", []acp.ContentBlockImage{{MIMEType: "image/svg+xml", Data: validImg.Data}}},
		{"invalid base64", []acp.ContentBlockImage{{MIMEType: "image/png", Data: "not-base64!!!"}}},
		{"empty data", []acp.ContentBlockImage{{MIMEType: "image/png", Data: ""}}},
		{"mixed valid and invalid", []acp.ContentBlockImage{validImg, {MIMEType: "image/png", Data: "not-base64!!!"}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := s.Send(ctx, protocol.Input{
				Mode:          protocol.ModePrompt,
				PromptRequest: protocol.Prompt("bad", "", tc.images...),
			})
			if !errors.Is(err, errs.ErrInvalid) {
				t.Fatalf("err = %v, want errs.ErrInvalid", err)
			}
		})
	}

	attachDir := filepath.Join(s.roleDir, "attachments")
	if _, err := os.Stat(attachDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("attachments dir exists after invalid inputs: %v", err)
	}
	if _, err := os.Stat(stdinFile); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("invalid inputs wrote to stdin: %v", err)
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

	if _, err := sess.Send(ctx, protocol.Input{Mode: protocol.ModePrompt, PromptRequest: protocol.Prompt("first", "in_1")}); err != nil {
		t.Fatal(err)
	}
	waitTurnEnd(false)

	if got, err := sess.SetConfig(ctx, "model", "m2"); err != nil || got.Model != "m2" || got.Effort != "low" {
		t.Fatalf("SetConfig(model) = %+v, %v", got, err)
	}
	if got, err := sess.SetConfig(ctx, "effort", "high"); err != nil || got.Model != "m2" || got.Effort != "high" {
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

func TestSessionInjectsDisableAutoUpdateWithoutMutatingEnv(t *testing.T) {
	dir := t.TempDir()
	envLog := filepath.Join(dir, "auto_update.txt")
	bin := filepath.Join(dir, "fake-agy")
	script := `#!/bin/sh
echo "$AGY_CLI_DISABLE_AUTO_UPDATE" > "` + envLog + `"
while IFS= read -r line; do
  printf '%s\n' '{"event":"step_update","step_update":{"conversation_id":"conv-env","step_index":0,"state":"DONE","step_type":"user_input"}}'
  printf '%s\n' '{"event":"result","result":{"conversation_id":"conv-env","status":"SUCCESS","response":"ok"}}'
done
`
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	vars := map[string]string{"CUSTOM_KEY": "val"}
	rt := New(Config{Binary: bin, StateDir: t.TempDir(), Env: proc.Env{Vars: vars}})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	sess, err := rt.Start(ctx, agent.SessionSpec{SessionID: "ses_env", Dir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close(ctx)

	if _, err := sess.Send(ctx, protocol.Input{Mode: protocol.ModePrompt, PromptRequest: protocol.Prompt("hi", "r1")}); err != nil {
		t.Fatal(err)
	}
	for {
		select {
		case <-ctx.Done():
			t.Fatal("timed out waiting for turn end")
		case ev := <-sess.Events():
			if agenttest.TurnEnded(ev) {
				goto done
			}
		}
	}
done:
	b, err := os.ReadFile(envLog)
	if err != nil || strings.TrimSpace(string(b)) != "true" {
		t.Fatalf("AGY_CLI_DISABLE_AUTO_UPDATE = %q, err = %v", string(b), err)
	}
	if _, mutated := vars["AGY_CLI_DISABLE_AUTO_UPDATE"]; mutated {
		t.Fatalf("caller Env.Vars was mutated: %v", vars)
	}
}

func TestSetConfigReconcilesEffortAndEmitsEmptySafeUpdate(t *testing.T) {
	bin, _ := fakeAgy(t)
	rt := New(Config{Binary: bin, StateDir: t.TempDir()})
	rt.catalog = agyModelCatalog{
		models: []protocol.ModelInfo{
			{ID: "gemini-4-neon", Name: "Gemini Neon", Efforts: []string{"low", "medium", "high", "xhigh"}, Default: true},
			{ID: "claude-opus-5-5", Name: "Claude Opus 5.5", Efforts: []string{"low", "medium", "high"}},
			{ID: "gemini-pro-orchestrator-neon", Name: "Orchestrator (Neon)", NoEffort: true},
		},
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	sess, err := rt.Start(ctx, agent.SessionSpec{
		SessionID: "ses_reconcile",
		Dir:       t.TempDir(),
		Model:     "gemini-4-neon",
		Effort:    "xhigh",
	})
	if err != nil {
		t.Fatal(err)
	}
	defer sess.Close(ctx)

	drainConfigUpdate := func() acp.SessionUpdateConfigOptionUpdate {
		t.Helper()
		deadline := time.After(2 * time.Second)
		for {
			select {
			case <-deadline:
				t.Fatal("timed out waiting for ConfigOptionUpdate")
			case ev := <-sess.Events():
				if u, ok := ev.Update.(acp.SessionUpdateConfigOptionUpdate); ok {
					return u
				}
			}
		}
	}

	drainConfigUpdate()
	drainConfigUpdate()

	cfg, err := sess.SetConfig(ctx, string(protocol.ConfigModel), "claude-opus-5-5")
	if err != nil || cfg.Model != "claude-opus-5-5" || cfg.Effort != "high" {
		t.Fatalf("SetConfig(claude-opus-5-5) = %+v, err = %v", cfg, err)
	}
	u := drainConfigUpdate()
	if m, _ := protocol.ModelOf(u); m != "claude-opus-5-5" {
		t.Fatalf("update model = %q, want claude-opus-5-5", m)
	}
	if e, _ := protocol.EffortOf(u); e != "high" {
		t.Fatalf("update effort = %q, want high", e)
	}

	cfg, err = sess.SetConfig(ctx, string(protocol.ConfigModel), "gemini-pro-orchestrator-neon")
	if err != nil || cfg.Model != "gemini-pro-orchestrator-neon" || cfg.Effort != "" {
		t.Fatalf("SetConfig(orchestrator) = %+v, err = %v", cfg, err)
	}
	u = drainConfigUpdate()
	if m, _ := protocol.ModelOf(u); m != "gemini-pro-orchestrator-neon" {
		t.Fatalf("update model = %q, want gemini-pro-orchestrator-neon", m)
	}
	if _, hasEffort := protocol.EffortOf(u); hasEffort {
		t.Fatalf("orchestrator update should not include effort: %+v", u)
	}

	cfg, err = sess.SetConfig(ctx, string(protocol.ConfigModel), "")
	if err != nil || cfg.Model != "" || cfg.Effort != "" {
		t.Fatalf("SetConfig(reset default) = %+v, err = %v", cfg, err)
	}
	u = drainConfigUpdate()
	if u.ConfigOptions == nil || len(u.ConfigOptions) != 0 {
		t.Fatalf("reset update ConfigOptions = %#v, want non-nil empty slice", u.ConfigOptions)
	}
}

func TestFingerprintIncludesGeminiConfigFiles(t *testing.T) {
	procHome := t.TempDir()
	envHome := t.TempDir()
	t.Setenv("HOME", procHome)
	bin := filepath.Join(t.TempDir(), "fake-agy")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\necho 1.6.4\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	rt := New(Config{Binary: bin, Env: proc.Env{Vars: map[string]string{"HOME": envHome}}})
	fp0 := rt.Fingerprint()

	ignored := filepath.Join(procHome, ".gemini", "antigravity-cli", "settings.json")
	if err := os.MkdirAll(filepath.Dir(ignored), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ignored, []byte("ignored"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := rt.Fingerprint(); got != fp0 {
		t.Fatalf("Fingerprint changed when non-env HOME was modified")
	}

	files := []string{
		filepath.Join(envHome, ".gemini", "antigravity-cli", "settings.json"),
		filepath.Join(envHome, ".gemini", "config", "config.json"),
		filepath.Join(envHome, ".gemini", "antigravity-unified-session"),
		filepath.Join(envHome, ".gemini", "antigravity-oauth-token"),
		filepath.Join(envHome, ".gemini", "antigravity-oauth-token-unified"),
	}
	prev := fp0
	for _, f := range files {
		if err := os.MkdirAll(filepath.Dir(f), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, []byte("v1"), 0o600); err != nil {
			t.Fatal(err)
		}
		next := rt.Fingerprint()
		if next == prev {
			t.Fatalf("Fingerprint did not change after creating %s", f)
		}
		prev = next
	}
}

func TestStartReconcilesEffortAndEmitsReconciledConfig(t *testing.T) {
	bin, argsFile := fakeAgy(t)
	rt := New(Config{Binary: bin, StateDir: t.TempDir()})
	rt.catalog = agyModelCatalog{
		models: []protocol.ModelInfo{
			{ID: "gemini-4-neon", Name: "Gemini Neon", Efforts: []string{"low", "medium", "high", "xhigh"}, Default: true},
			{ID: "claude-opus-5-5", Name: "Claude Opus 5.5", Efforts: []string{"low", "medium", "high"}},
			{ID: "gemini-pro-orchestrator-neon", Name: "Orchestrator (Neon)", NoEffort: true},
		},
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	waitArgsLines := func(want int) []string {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for {
			b, err := os.ReadFile(argsFile)
			if err == nil {
				trimmed := strings.TrimSpace(string(b))
				if trimmed != "" {
					lines := strings.Split(trimmed, "\n")
					if len(lines) >= want {
						return lines
					}
				}
			}
			if time.Now().After(deadline) {
				t.Fatalf("timed out waiting for %d spawn lines in %s", want, argsFile)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}

	s1, err := rt.Start(ctx, agent.SessionSpec{
		SessionID: "ses_start_clamp",
		Dir:       t.TempDir(),
		Model:     "claude-opus-5-5",
		Effort:    "xhigh",
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := s1.(*session).spec.Effort; got != "high" {
		t.Fatalf("clamped spec.Effort = %q, want high", got)
	}
	var gotEfforts []string
	deadline := time.After(2 * time.Second)
	for len(gotEfforts) < 1 {
		select {
		case <-deadline:
			t.Fatal("timed out waiting for startup effort ConfigOptionUpdate")
		case ev := <-s1.Events():
			if u, ok := ev.Update.(acp.SessionUpdateConfigOptionUpdate); ok {
				if e, ok := protocol.EffortOf(u); ok {
					gotEfforts = append(gotEfforts, e)
				}
			}
		}
	}
	if len(gotEfforts) != 1 || gotEfforts[0] != "high" {
		t.Fatalf("startup efforts = %v, want [high]", gotEfforts)
	}
	waitArgsLines(1)
	_ = s1.Close(ctx)

	s2, err := rt.Start(ctx, agent.SessionSpec{
		SessionID: "ses_start_noeffort",
		Dir:       t.TempDir(),
		Model:     "gemini-pro-orchestrator-neon",
		Effort:    "high",
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := s2.(*session).spec.Effort; got != "" {
		t.Fatalf("NoEffort spec.Effort = %q, want empty", got)
	}
	lines := waitArgsLines(2)
	_ = s2.Close(ctx)
	for ev := range s2.Events() {
		if u, ok := ev.Update.(acp.SessionUpdateConfigOptionUpdate); ok {
			if e, ok := protocol.EffortOf(u); ok {
				t.Fatalf("NoEffort startup emitted effort %q", e)
			}
		}
	}

	if len(lines) != 2 {
		t.Fatalf("spawn lines = %d (%q), want 2", len(lines), strings.Join(lines, "\n"))
	}
	if !strings.Contains(lines[0], "--model claude-opus-5-5 --effort high") {
		t.Fatalf("line[0] = %q", lines[0])
	}
	if strings.Contains(lines[1], "--effort") {
		t.Fatalf("line[1] unexpectedly passed --effort: %q", lines[1])
	}
}
