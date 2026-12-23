package claude

import (
	"slices"
	"testing"

	"github.com/austiecodes/solax/internal/agent/agenttest"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/command"
	"github.com/austiecodes/solax/pkg/protocol"
)

func TestGoldenToolAndText(t *testing.T) {
	d := NewDecoder()
	d.NoteInput("input-1", "prompt")
	evs := agenttest.Replay(t, d, agenttest.Transcript(protocol.KindClaude, "tool_and_text.jsonl"))
	agenttest.CheckTurns(t, evs)
	if _, ok := agenttest.End(evs[len(evs)-1]).(acp.IdleStateUpdateEndTurn); !ok {
		t.Fatalf("last event = %+v, want end_turn", evs[len(evs)-1])
	}
	var tool, text bool
	for _, e := range evs {
		switch u := e.Update.(type) {
		case acp.SessionUpdateToolCallUpdate:
			tool = tool || (u.Kind.Or("") == acp.ToolKindExecute && protocol.ToolText(u.Content.Or(nil)) != "")
		case acp.SessionUpdateAgentMessage:
			text = text || agenttest.Text(e.Update) == "hello"
		}
	}
	if !tool || !text {
		t.Fatalf("execute tool with output = %v, final text \"hello\" = %v", tool, text)
	}
}

func TestPermissionDenied(t *testing.T) {
	d := NewDecoder()
	recs := []string{
		`{"type":"assistant","message":{"id":"msg_1","role":"assistant","content":[{"type":"tool_use","id":"toolu_1","name":"Bash","input":{"command":"touch a"}}]},"session_id":"s"}`,
		`{"type":"system","subtype":"permission_denied","tool_name":"Bash","tool_use_id":"toolu_1","decision_reason_type":"asyncAgent","decision_reason_code":null,"decision_reason":"no approval surface in this session; permission request denied automatically","message":"Permission for this tool use was denied.","uuid":"u","session_id":"s"}`,
		`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_1","content":"Permission for this tool use was denied.","is_error":true}]},"session_id":"s"}`,
	}
	var last protocol.Event
	for _, rec := range recs {
		evs, err := d.Decode([]byte(rec))
		if err != nil {
			t.Fatalf("decode %s: %v", rec, err)
		}
		if len(evs) > 0 {
			last = evs[len(evs)-1]
		}
	}
	if call, ok := last.Update.(acp.SessionUpdateToolCallUpdate); !ok || call.ToolCallID != "toolu_1" || call.Status.Or("") != acp.ToolCallStatusFailed {
		t.Fatalf("last event = %+v, want a failed toolu_1", last)
	}
}

func TestPermissionModeWarning(t *testing.T) {
	tests := []struct {
		mode, init string
		want       int
	}{
		{"bypassPermissions", "default", 1},
		{"bypassPermissions", "bypassPermissions", 0},
		{"", "default", 0},
	}
	for _, tt := range tests {
		d := NewDecoder()
		d.Mode = tt.mode
		rec := `{"type":"system","subtype":"init","permissionMode":"` + tt.init + `","session_id":"s"}`
		var got int
		for range 2 {
			evs, err := d.Decode([]byte(rec))
			if err != nil {
				t.Fatal(err)
			}
			for _, e := range evs {
				if n, ok := e.Update.(acp.SessionUpdateNotice); ok && protocol.NoticeCode(n) == "permission_mode" {
					got++
				}
			}
		}
		if got != tt.want {
			t.Errorf("mode %q, init %q: %d warnings, want %d", tt.mode, tt.init, got, tt.want)
		}
	}
}

func TestReplaySteer(t *testing.T) {
	d := NewDecoder()
	replay := func(text string) string {
		return `{"type":"user","isReplay":true,"message":{"role":"user","content":[{"type":"text","text":"` + text + `"}]},"session_id":"s"}`
	}
	d.NoteInput("in_1", "run sleep")
	var evs []protocol.Event
	decode := func(recs ...string) {
		for _, rec := range recs {
			out, err := d.Decode([]byte(rec))
			if err != nil {
				t.Fatalf("decode %s: %v", rec, err)
			}
			evs = append(evs, out...)
		}
	}
	decode(replay("run sleep"),
		`{"type":"assistant","message":{"id":"msg_1","role":"assistant","content":[{"type":"tool_use","id":"toolu_1","name":"Bash","input":{"command":"sleep 6"}}]},"session_id":"s"}`)
	d.NoteInput("in_2", "echo second too")
	decode(`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_1","content":"first"}]},"session_id":"s"}`,
		replay("echo second too"),
		`{"type":"assistant","message":{"id":"msg_2","role":"assistant","content":[{"type":"text","text":"first, second"}]},"session_id":"s"}`,
		`{"type":"result","subtype":"success","result":"first, second","session_id":"s"}`)
	agenttest.CheckTurns(t, evs)

	want := []string{
		"user_message in_1",
		"turn-1 running input",
		"turn-1 tool_call_update toolu_1 in_progress",
		"turn-1 tool_call_update toolu_1 completed",
		"turn-1 user_message in_2",
		"turn-1 agent_message msg_2:0",
		"turn-1 end_turn",
	}
	if got := agenttest.Lines(evs); !slices.Equal(got, want) {
		t.Fatalf("events = %q, want %q", got, want)
	}

	evs = nil
	decode(`{"type":"assistant","message":{"id":"msg_3","role":"assistant","content":[{"type":"text","text":"more"}]},"session_id":"s"}`)
	if got := agenttest.Lines(evs[:1]); got[0] != "turn-2 running auto" {
		t.Fatalf("first event = %q, want an auto turn", got)
	}
}

func TestCommandWithoutReplay(t *testing.T) {
	d := NewDecoder()
	d.NoteCommand("cmd_1", "/context")
	var evs []protocol.Event
	for _, rec := range []string{
		`{"type":"assistant","message":{"id":"m1","role":"assistant","content":[{"type":"text","text":"## Context"}]},"session_id":"s"}`,
		`{"type":"result","subtype":"success","result":"## Context","session_id":"s"}`,
	} {
		out, err := d.Decode([]byte(rec))
		if err != nil {
			t.Fatal(err)
		}
		evs = append(evs, out...)
	}
	agenttest.CheckTurns(t, evs)
	if got, want := agenttest.Lines(evs[:2]), []string{"user_message cmd_1", "turn-1 running input"}; !slices.Equal(got, want) {
		t.Fatalf("first events = %q, want %q", got, want)
	}
	d.NoteInput("in_2", "next")
	out, err := d.Decode([]byte(`{"type":"user","isReplay":true,"message":{"role":"user","content":[{"type":"text","text":"next"}]},"session_id":"s"}`))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := agenttest.Lines(out), []string{"user_message in_2"}; !slices.Equal(got, want) {
		t.Fatalf("next replay = %q, want %q", got, want)
	}
}

func TestCommandList(t *testing.T) {
	d := NewDecoder()
	d.SessionID = "sid-1"
	decode := func(rec string) []protocol.Event {
		t.Helper()
		out, err := d.Decode([]byte(rec))
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	names := func(cmds []command.Command) []string {
		var out []string
		for _, c := range cmds {
			out = append(out, c.Name)
		}
		return out
	}
	if got := names(d.Commands()); !slices.Equal(got, []string{"clear", "compact"}) {
		t.Fatalf("initial commands = %q", got)
	}

	init := `{"type":"system","subtype":"init","session_id":"sid-1","model":"m1","slash_commands":["clear","compact","doctor","review"],"terminal_slash_commands":["doctor"]}`
	evs := decode(init)
	if got, want := agenttest.Lines(evs), []string{"config_option_update", string(protocol.LifecycleUpdated), "available_commands_update"}; !slices.Equal(got, want) {
		t.Fatalf("init events = %q, want %q", got, want)
	}
	config, _ := evs[0].Update.(acp.SessionUpdateConfigOptionUpdate)
	if model, _ := protocol.ModelOf(config); model != "m1" {
		t.Fatalf("model = %q, want m1", model)
	}
	if l, _ := protocol.LifecycleOf(evs[1].Update); l.Ref == nil || l.Ref.NativeID != "sid-1" {
		t.Fatalf("update = %+v, want sid-1", l)
	}
	cmds := commandsOf(evs[2])
	if !slices.Equal(names(cmds), []string{"clear", "compact", "doctor", "review"}) {
		t.Fatalf("init commands = %q", names(cmds))
	}
	if doctor := cmds[2]; doctor.Unsupported != command.UnsupportedTerminal {
		t.Fatalf("doctor = %+v, want terminal unsupported", doctor)
	}
	if clear := cmds[0]; clear.Scope != command.ScopeSuper || !slices.Equal(clear.Aliases, []string{"reset", "new"}) {
		t.Fatalf("clear = %+v, want super scope with aliases", clear)
	}
	if evs := decode(init); len(evs) != 0 {
		t.Fatalf("unchanged init events = %+v, want none", evs)
	}

	evs = decode(`{"type":"control_response","response":{"subtype":"success","request_id":"solax-init","response":{"commands":[` +
		`{"name":"clear","description":"Clear history","aliases":["reset","new"],"builtin":true},` +
		`{"name":"doctor","description":"Check install","builtin":true},` +
		`{"name":"review","description":"Review code","argumentHint":"[pr]"}]}}}`)
	if len(evs) != 1 || !slices.Equal(names(commandsOf(evs[0])), []string{"clear", "doctor", "review", "compact"}) {
		t.Fatalf("rich update = %+v, want clear, doctor, review, compact", evs)
	}
	cmds = commandsOf(evs[0])
	if doctor := cmds[1]; doctor.Description != "Check install" || doctor.Unsupported != command.UnsupportedTerminal {
		t.Fatalf("rich doctor = %+v, want description and unsupported", doctor)
	}
	if review := cmds[2]; review.Description != "Review code" || review.ArgsHint != "[pr]" || review.Source != command.SourceSkill {
		t.Fatalf("review = %+v", review)
	}
	if evs := decode(`{"type":"control_response","response":{"subtype":"success","request_id":"int-1"}}`); len(evs) != 0 {
		t.Fatalf("other control response events = %+v", evs)
	}

	d.NoteCommand("cmd_1", "/clear")
	var all []protocol.Event
	for _, rec := range []string{
		`{"type":"conversation_reset","session_id":"sid-1","trigger":"clear"}`,
		`{"type":"system","subtype":"init","session_id":"sid-2","model":"m1","slash_commands":["clear","compact","doctor","review"],"terminal_slash_commands":["doctor"]}`,
		`{"type":"result","subtype":"success","result":"","session_id":"sid-2"}`,
	} {
		all = append(all, decode(rec)...)
	}
	agenttest.CheckTurns(t, all)
	want := []string{
		"user_message cmd_1",
		"available_commands_update",
		"config_option_update",
		string(protocol.LifecycleReset),
		"turn-1 running input",
		"turn-1 end_turn",
	}
	if got := agenttest.Lines(all); !slices.Equal(got, want) {
		t.Fatalf("clear events = %q, want %q", got, want)
	}
	if reset, _ := protocol.LifecycleOf(all[3].Update); reset.Ref == nil || reset.Ref.NativeID != "sid-2" {
		t.Fatalf("reset = %+v, want sid-2", reset)
	}
	if got := names(commandsOf(all[1])); !slices.Equal(got, []string{"clear", "doctor", "review", "compact"}) {
		t.Fatalf("reset commands = %q, want the full command list", got)
	}
}

func TestStaleCommandSkippedOnReplay(t *testing.T) {
	d := NewDecoder()
	d.NoteCommand("cmd_1", "/mute")
	d.NoteInput("in_2", "hello")
	evs, err := d.Decode([]byte(`{"type":"user","isReplay":true,"message":{"role":"user","content":[{"type":"text","text":"<system-reminder>x</system-reminder>"},{"type":"text","text":"hello"}]}}`))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := agenttest.Lines(evs), []string{"user_message cmd_1", "user_message in_2"}; !slices.Equal(got, want) || agenttest.Text(evs[1].Update) != "hello" {
		t.Fatalf("replay events = %q, want %q with text hello", got, want)
	}

	d.NoteCommand("cmd_3", "/review")
	evs, err = d.Decode([]byte(`{"type":"user","isReplay":true,"message":{"role":"user","content":"<command-name>/review</command-name>"}}`))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := agenttest.Lines(evs), []string{"user_message cmd_3"}; !slices.Equal(got, want) {
		t.Fatalf("command replay events = %q, want %q", got, want)
	}
}

func TestForeignSessionIDIsNotReset(t *testing.T) {
	d := NewDecoder()
	d.SessionID = "sid-1"
	decode := func(rec string) []protocol.Event {
		t.Helper()
		out, err := d.Decode([]byte(rec))
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	for _, e := range decode(`{"type":"system","subtype":"init","session_id":"sid-other","model":"m1","slash_commands":["clear","compact","review"]}`) {
		l, ok := protocol.LifecycleOf(e.Update)
		if ok && l.Kind == protocol.LifecycleReset {
			t.Fatalf("init with another session id = %+v, want no reset", e)
		}
		if ok && l.Ref != nil && l.Ref.NativeID != "sid-1" {
			t.Fatalf("session ref = %+v, want sid-1", l.Ref)
		}
	}
	d.NoteCommand("cmd_1", "/new")
	evs := decode(`{"type":"system","subtype":"init","session_id":"sid-2","model":"m1","slash_commands":["clear","compact","review"]}`)
	if got, want := agenttest.Lines(evs), []string{"available_commands_update", "config_option_update", string(protocol.LifecycleReset)}; !slices.Equal(got, want) {
		t.Fatalf("init after /new = %q, want %q", got, want)
	}
	if reset, _ := protocol.LifecycleOf(evs[2].Update); reset.Ref == nil || reset.Ref.NativeID != "sid-2" {
		t.Fatalf("reset = %+v, want a reset to sid-2", reset)
	}
}

func TestSteerAbortedStreamingStaysInSameTurn(t *testing.T) {
	d := NewDecoder()
	d.NoteInput("in_1", "audit everything")
	var evs []protocol.Event
	decode := func(recs ...string) {
		t.Helper()
		for _, rec := range recs {
			out, err := d.Decode([]byte(rec))
			if err != nil {
				t.Fatalf("decode %s: %v", rec, err)
			}
			evs = append(evs, out...)
		}
	}
	decode(
		`{"type":"user","isReplay":true,"message":{"role":"user","content":[{"type":"text","text":"audit everything"}]}}`,
		`{"type":"assistant","message":{"id":"m1","role":"assistant","content":[{"type":"text","text":"Starting full audit..."}]}}`,
	)
	d.NoteSteer("in_2", "only BiuBot", "uuid-steer-1")
	decode(
		`{"type":"result","subtype":"error_during_execution","terminal_reason":"aborted_streaming","usage":{"input_tokens":100,"output_tokens":20},"total_cost_usd":0.01}`,
		`{"type":"user","isReplay":true,"uuid":"uuid-steer-1","message":{"role":"user","content":[{"type":"text","text":"only BiuBot"}]}}`,
		`{"type":"assistant","message":{"id":"m2","role":"assistant","content":[{"type":"text","text":"Checked BiuBot."}]}}`,
		`{"type":"result","subtype":"success","result":"Checked BiuBot.","usage":{"input_tokens":150,"output_tokens":30},"total_cost_usd":0.02}`,
	)
	agenttest.CheckTurns(t, evs)

	var turnsStarted, turnsEnded int
	var steer string
	for _, e := range evs {
		switch {
		case agenttest.TurnStarted(e):
			turnsStarted++
		case agenttest.TurnEnded(e):
			turnsEnded++
		case agenttest.ID(e.Update) == "in_2":
			steer = e.Update.Tag() + "=" + agenttest.Text(e.Update)
		}
	}
	if turnsStarted != 1 || turnsEnded != 1 {
		t.Fatalf("turns started=%d ended=%d, want 1 and 1", turnsStarted, turnsEnded)
	}
	if steer != "user_message=only BiuBot" {
		t.Fatalf("steer = %q, want the in_2 user message", steer)
	}
	end, ok := agenttest.End(evs[len(evs)-1]).(acp.IdleStateUpdateEndTurn)
	if !ok || end.Usage == nil || end.Usage.InputTokens != 250 || end.Usage.OutputTokens != 50 {
		t.Fatalf("last event = %+v, want end_turn with combined usage (250/50)", evs[len(evs)-1])
	}
}

func TestSteerHeldResultSettlesOnCancelOrReplay(t *testing.T) {
	t.Run("cancelled steer releases held result", func(t *testing.T) {
		d := NewDecoder()
		d.NoteInput("in_1", "first")
		var evs []protocol.Event
		decode := func(rec string) {
			t.Helper()
			out, err := d.Decode([]byte(rec))
			if err != nil {
				t.Fatal(err)
			}
			evs = append(evs, out...)
		}
		decode(`{"type":"user","isReplay":true,"message":{"role":"user","content":[{"type":"text","text":"first"}]}}`)
		decode(`{"type":"assistant","message":{"id":"m1","role":"assistant","content":[{"type":"text","text":"done"}]}}`)
		d.NoteSteer("in_2", "late steer", "uuid-late")
		decode(`{"type":"result","subtype":"success","result":"done","user_message_uuids":["uuid-first"]}`)
		if !d.Busy() {
			t.Fatal("decoder closed turn before pending steer settled")
		}
		decode(`{"type":"command_lifecycle","command_uuid":"uuid-late","state":"cancelled"}`)
		if d.Busy() {
			t.Fatal("decoder stayed busy after steer was cancelled")
		}
		agenttest.CheckTurns(t, evs)
		end, ok := agenttest.End(evs[len(evs)-1]).(acp.IdleStateUpdateEndTurn)
		if answer, _ := protocol.Answer(end); !ok || answer != "done" {
			t.Fatalf("last event = %+v, want end_turn with answer done", evs[len(evs)-1])
		}
	})

	t.Run("replayed steer absorbs held result and continues", func(t *testing.T) {
		d := NewDecoder()
		d.NoteInput("in_1", "first")
		var evs []protocol.Event
		decode := func(rec string) {
			t.Helper()
			out, err := d.Decode([]byte(rec))
			if err != nil {
				t.Fatal(err)
			}
			evs = append(evs, out...)
		}
		decode(`{"type":"user","isReplay":true,"message":{"role":"user","content":[{"type":"text","text":"first"}]}}`)
		decode(`{"type":"assistant","message":{"id":"m1","role":"assistant","content":[{"type":"text","text":"part 1"}]}}`)
		d.NoteSteer("in_2", "also part 2", "uuid-s2")
		decode(`{"type":"result","subtype":"success","result":"part 1","user_message_uuids":["uuid-first"],"usage":{"input_tokens":10,"output_tokens":5}}`)
		decode(`{"type":"user","isReplay":true,"uuid":"uuid-s2","message":{"role":"user","content":[{"type":"text","text":"also part 2"}]}}`)
		decode(`{"type":"assistant","message":{"id":"m2","role":"assistant","content":[{"type":"text","text":"part 2"}]}}`)
		decode(`{"type":"result","subtype":"success","result":"part 2","user_message_uuids":["uuid-s2"],"usage":{"input_tokens":20,"output_tokens":7}}`)
		agenttest.CheckTurns(t, evs)
		end, ok := agenttest.End(evs[len(evs)-1]).(acp.IdleStateUpdateEndTurn)
		if !ok || end.Usage == nil || end.Usage.InputTokens != 30 || end.Usage.OutputTokens != 12 {
			t.Fatalf("last event = %+v, want end_turn with combined usage 30/12", evs[len(evs)-1])
		}
	})
}

func commandsOf(e protocol.Event) []command.Command {
	u, _ := e.Update.(acp.SessionUpdateAvailableCommandsUpdate)
	return command.FromACP(u.AvailableCommands)
}

func TestSessionTitleEventsAndReset(t *testing.T) {
	d := NewDecoder()
	decode := func(rec string) []protocol.Event {
		t.Helper()
		evs, err := d.Decode([]byte(rec))
		if err != nil {
			t.Fatalf("Decode(%s): %v", rec, err)
		}
		return evs
	}

	if evs := decode(`{"type":"system","subtype":"session_title_changed","title":"   "}`); len(evs) != 0 {
		t.Fatalf("blank title = %+v, want none", evs)
	}
	evs := decode(`{"type":"system","subtype":"session_title_changed","title":"Fix auth middleware"}`)
	if len(evs) != 1 {
		t.Fatalf("session_title_changed = %+v", evs)
	}
	if u, ok := evs[0].Update.(acp.SessionUpdateSessionInfoUpdate); !ok || u.Title.Or("") != "Fix auth middleware" {
		t.Fatalf("update = %+v", evs[0].Update)
	}

	// Duplicate title is ignored.
	if evs := decode(`{"type":"ai-title","aiTitle":"Fix auth middleware"}`); len(evs) != 0 {
		t.Fatalf("duplicate ai-title = %+v, want none", evs)
	}

	// Custom title updates cleanly.
	evs = decode(`{"type":"custom-title","customTitle":"Renamed Auth Fix"}`)
	if len(evs) != 1 || evs[0].Update.(acp.SessionUpdateSessionInfoUpdate).Title.Or("") != "Renamed Auth Fix" {
		t.Fatalf("custom-title = %+v", evs)
	}

	// Reset clears title dedup so the next session can emit any title.
	decode(`{"type":"conversation_reset","session_id":"old"}`)
	decode(`{"type":"system","subtype":"init","session_id":"new"}`)
	evs = decode(`{"type":"system","subtype":"session_title_changed","title":"Renamed Auth Fix"}`)
	if len(evs) != 1 {
		t.Fatalf("title after reset = %+v, want 1 event", evs)
	}
}
