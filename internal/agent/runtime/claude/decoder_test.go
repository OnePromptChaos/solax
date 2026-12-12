package claude

import (
	"slices"
	"testing"

	"github.com/austiecodes/solax/internal/agent/agenttest"
	"github.com/austiecodes/solax/pkg/command"
	"github.com/austiecodes/solax/pkg/protocol"
)

func TestGoldenToolAndText(t *testing.T) {
	evs := agenttest.Replay(t, NewDecoder(), agenttest.Transcript(protocol.KindClaude, "tool_and_text.jsonl"))
	agenttest.CheckTurns(t, evs)
	last := evs[len(evs)-1]
	if last.Type() != protocol.TurnCompleted || last.Turn().Status != protocol.TurnOK {
		t.Fatalf("last event = %+v, want a completed turn", last)
	}
	var tool, text bool
	for _, e := range evs {
		if e.Type() != protocol.ItemCompleted {
			continue
		}
		switch e.Item().Kind {
		case protocol.ItemToolCall:
			tool = e.Item().Tool.Class == protocol.ToolShell && e.Item().Tool.Output != ""
		case protocol.ItemAgentMessage:
			text = text || e.Item().Text == "hello"
		}
	}
	if !tool || !text {
		t.Fatalf("shell tool with output = %v, final text \"hello\" = %v", tool, text)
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
	if last.Type() != protocol.ItemCompleted || last.Item().ID != "toolu_1" || last.Item().Status != protocol.StatusFailed {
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
				if e.Type() == protocol.NoticeEmitted && e.Notice().Code == "permission_mode" {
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

	var got []string
	for _, e := range evs {
		switch {
		case e.Type() == protocol.TurnStarted:
			got = append(got, "turn:"+string(e.Turn().Cause))
		case e.Type() == protocol.ItemCompleted:
			got = append(got, e.Item().ID+"@"+e.TurnID)
		case e.Type() == protocol.TurnCompleted:
			got = append(got, "end")
		}
	}
	want := []string{"in_1@", "turn:input", "toolu_1@turn-1", "in_2@turn-1", "msg_2:0@turn-1", "end"}
	if !slices.Equal(got, want) {
		t.Fatalf("events = %v, want %v", got, want)
	}

	evs = nil
	decode(`{"type":"assistant","message":{"id":"msg_3","role":"assistant","content":[{"type":"text","text":"more"}]},"session_id":"s"}`)
	if evs[0].Type() != protocol.TurnStarted || evs[0].Turn().Cause != protocol.CauseAuto {
		t.Fatalf("first event = %+v, want an auto turn", evs[0])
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
	if evs[0].Type() != protocol.ItemCompleted || evs[0].Item().ID != "cmd_1" || evs[0].Item().Kind != protocol.ItemUserMessage {
		t.Fatalf("first event = %+v, want cmd_1 user message", evs[0])
	}
	if evs[1].Type() != protocol.TurnStarted || evs[1].Turn().Cause != protocol.CauseInput {
		t.Fatalf("second event = %+v, want input turn", evs[1])
	}
	d.NoteInput("in_2", "next")
	out, err := d.Decode([]byte(`{"type":"user","isReplay":true,"message":{"role":"user","content":[{"type":"text","text":"next"}]},"session_id":"s"}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 1 || out[0].Item().ID != "in_2" {
		t.Fatalf("next replay = %+v, want in_2", out)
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
	if len(evs) != 1 || evs[0].Type() != protocol.SessionUpdated || !slices.Equal(names(evs[0].Session().Commands), []string{"clear", "compact", "doctor", "review"}) {
		t.Fatalf("init events = %+v, want one update with doctor marked unsupported", evs)
	}
	if doctor := evs[0].Session().Commands[2]; doctor.Unsupported != command.UnsupportedTerminal {
		t.Fatalf("doctor = %+v, want terminal unsupported", doctor)
	}
	if evs[0].Session().Model != "m1" || evs[0].Session().Ref.NativeID != "sid-1" {
		t.Fatalf("update session = %+v", evs[0].Session())
	}
	if clear := evs[0].Session().Commands[0]; clear.Scope != command.ScopeSuper || !slices.Equal(clear.Aliases, []string{"reset", "new"}) {
		t.Fatalf("clear = %+v, want super scope with aliases", clear)
	}
	if evs := decode(init); len(evs) != 0 {
		t.Fatalf("unchanged init events = %+v, want none", evs)
	}

	evs = decode(`{"type":"control_response","response":{"subtype":"success","request_id":"solax-init","response":{"commands":[` +
		`{"name":"clear","description":"Clear history","aliases":["reset","new"],"builtin":true},` +
		`{"name":"doctor","description":"Check install","builtin":true},` +
		`{"name":"review","description":"Review code","argumentHint":"[pr]"}]}}}`)
	if len(evs) != 1 || !slices.Equal(names(evs[0].Session().Commands), []string{"clear", "doctor", "review", "compact"}) {
		t.Fatalf("rich update = %+v, want clear, doctor, review, compact", evs)
	}
	if doctor := evs[0].Session().Commands[1]; doctor.Description != "Check install" || doctor.Unsupported != command.UnsupportedTerminal {
		t.Fatalf("rich doctor = %+v, want description and unsupported", doctor)
	}
	if review := evs[0].Session().Commands[2]; review.Description != "Review code" || review.ArgsHint != "[pr]" || review.Source != command.SourceSkill {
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
	var types []protocol.EventType
	for _, e := range all {
		types = append(types, e.Type())
	}
	want := []protocol.EventType{protocol.ItemCompleted, protocol.SessionReset, protocol.TurnStarted, protocol.TurnCompleted}
	if !slices.Equal(types, want) {
		t.Fatalf("clear events = %q, want %q", types, want)
	}
	if all[0].Item().ID != "cmd_1" || all[0].Item().Kind != protocol.ItemUserMessage || all[2].Turn().Cause != protocol.CauseInput {
		t.Fatalf("clear events = %+v", all)
	}
	reset := all[1].Session()
	if reset.Ref.NativeID != "sid-2" || !slices.Equal(names(reset.Commands), []string{"clear", "doctor", "review", "compact"}) {
		t.Fatalf("reset = %+v, want sid-2 with the full command list", reset)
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
	if len(evs) != 2 || evs[0].Item().ID != "cmd_1" || evs[1].Item().ID != "in_2" || evs[1].Item().Text != "hello" {
		t.Fatalf("replay events = %+v, want cmd_1 then in_2", evs)
	}

	d.NoteCommand("cmd_3", "/review")
	evs, err = d.Decode([]byte(`{"type":"user","isReplay":true,"message":{"role":"user","content":"<command-name>/review</command-name>"}}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) != 1 || evs[0].Item().ID != "cmd_3" {
		t.Fatalf("command replay events = %+v, want cmd_3", evs)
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
		if e.Type() == protocol.SessionReset {
			t.Fatalf("init with another session id = %+v, want no reset", e)
		}
		if e.Session() != nil && e.Session().Ref.NativeID != "sid-1" {
			t.Fatalf("session ref = %+v, want sid-1", e.Session().Ref)
		}
	}
	d.NoteCommand("cmd_1", "/new")
	evs := decode(`{"type":"system","subtype":"init","session_id":"sid-2","model":"m1","slash_commands":["clear","compact","review"]}`)
	if len(evs) != 1 || evs[0].Type() != protocol.SessionReset || evs[0].Session().Ref.NativeID != "sid-2" {
		t.Fatalf("init after /new = %+v, want a reset to sid-2", evs)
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
	var lastTurn *protocol.Turn
	var steerMsg *protocol.Item
	for _, e := range evs {
		switch e.Type() {
		case protocol.TurnStarted:
			turnsStarted++
		case protocol.TurnCompleted:
			turnsEnded++
			lastTurn = e.Turn()
		case protocol.ItemCompleted:
			if e.Item() != nil && e.Item().ID == "in_2" {
				steerMsg = e.Item()
			}
		}
	}
	if turnsStarted != 1 || turnsEnded != 1 {
		t.Fatalf("turns started=%d ended=%d, want 1 and 1", turnsStarted, turnsEnded)
	}
	if steerMsg == nil || steerMsg.Kind != protocol.ItemUserMessage || steerMsg.Text != "only BiuBot" {
		t.Fatalf("steerMsg = %+v, want in_2 user message", steerMsg)
	}
	if lastTurn == nil || lastTurn.Status != protocol.TurnOK || lastTurn.Usage == nil || lastTurn.Usage.Input != 250 || lastTurn.Usage.Output != 50 {
		t.Fatalf("lastTurn = %+v, want OK with combined usage (250/50)", lastTurn)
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
		last := evs[len(evs)-1]
		if last.Type() != protocol.TurnCompleted || last.Turn().Status != protocol.TurnOK || last.Turn().Answer == nil || *lastTurnAnswer(last) != "done" {
			t.Fatalf("last event = %+v, want TurnCompleted(OK, done)", last)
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
		last := evs[len(evs)-1]
		if last.Type() != protocol.TurnCompleted || last.Turn().Status != protocol.TurnOK || last.Turn().Usage.Input != 30 || last.Turn().Usage.Output != 12 {
			t.Fatalf("last event = %+v, want combined usage 30/12", last)
		}
	})
}

func lastTurnAnswer(e protocol.Event) *string { return e.Turn().Answer }
