package protocol_test

import (
	"reflect"
	"testing"

	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/acp/v2/optional"
	"github.com/austiecodes/solax/pkg/command"
	"github.com/austiecodes/solax/pkg/protocol"
)

func TestUpdatesAreValidACP(t *testing.T) {
	exit := 2
	call := acp.SessionUpdateToolCallUpdate{
		ToolCallID: "c1",
		Name:       optional.Of("apply_patch"),
		Kind:       optional.Of(acp.ToolKindEdit),
		Status:     optional.Of(acp.ToolCallStatusFailed),
		RawInput:   []byte(`{"path":"/a.go"}`),
		Content: optional.Of([]acp.ToolCallContent{
			protocol.FileDiff(acp.NewDiffChange(acp.DiffChangeModify{Path: "/a.go"}), "--- a/a.go\n+++ b/a.go\n"),
			protocol.FileDiff(acp.NewDiffChange(acp.DiffChangeMove{OldPath: "/b.go", Path: "/c.go"}), ""),
		}),
		Meta: protocol.ToolMeta{Class: protocol.ToolScript, ExitCode: &exit, Declined: true, Parent: "c0"}.Meta(),
	}
	updates := map[string]acp.SessionUpdate{
		"message chunk":  protocol.MessageChunk("m1", "he"),
		"thought chunk":  protocol.ThoughtChunk("m1", "hm"),
		"message start":  protocol.MessageStart("m1"),
		"thought start":  protocol.ThoughtStart("m1"),
		"message":        protocol.AgentMessage("m1", "hello"),
		"thought":        protocol.AgentThought("m1", "hm"),
		"user message":   protocol.UserMessage("in_1", "hi"),
		"plan":           protocol.Plan("p1", "- [ ] step"),
		"compaction":     protocol.Compaction("k1", acp.CompactionStatusFailed, "boom"),
		"notice":         protocol.Notice(acp.NoticeSeverityWarning, "retry", "retry 1/3"),
		"running":        protocol.Running(protocol.CauseInput),
		"end turn":       protocol.EndTurn("done", &acp.Usage{InputTokens: 3, OutputTokens: 4, TotalTokens: 7}),
		"cancelled":      protocol.Cancelled(nil),
		"failed":         protocol.Failed("boom", nil),
		"tool call":      acp.NewSessionUpdate(call),
		"tool chunk":     protocol.ToolOutputChunk("c1", "out"),
		"commands":       command.Update([]command.Command{{Name: "build", ArgsHint: "<target>"}, {Name: "review", Source: command.SourceSkill}}),
		"session start":  protocol.Lifecycle{Kind: protocol.LifecycleStarted, Ref: &protocol.SessionRef{Kind: protocol.KindPi, NativeID: "n1"}}.Update(),
		"session exit":   protocol.Lifecycle{Kind: protocol.LifecycleExited, ExitCode: &exit, Reason: "killed"}.Update(),
		"command done":   protocol.Lifecycle{Kind: protocol.LifecycleCommandDone}.Update(),
		"session update": protocol.Lifecycle{Kind: protocol.LifecycleUpdated, Ref: &protocol.SessionRef{Kind: protocol.KindPi, NativeID: "n2"}}.Update(),
		"model":          protocol.ModelOption("claude-opus-5-5"),
	}
	for name, u := range updates {
		t.Run(name, func(t *testing.T) {
			got, data := roundTrip(t, protocol.NewEvent("turn-1", u))
			if !reflect.DeepEqual(got.Update, u) {
				t.Fatalf("decoded %s as %+v, want %+v", data, got.Update, u)
			}
		})
	}
}

func TestTurnFacts(t *testing.T) {
	running, _ := roundTrip(t, protocol.NewEvent("t", protocol.Running(protocol.CauseAuto)))
	if s, ok := protocol.StateOf(running.Update).(acp.StateUpdateRunning); !ok || protocol.CauseOf(s) != protocol.CauseAuto {
		t.Fatalf("running = %+v, want cause auto", running.Update)
	}
	for _, answer := range []string{"done", ""} {
		end, _ := roundTrip(t, protocol.NewEvent("t", protocol.EndTurn(answer, nil)))
		idle, _ := protocol.StateOf(end.Update).(acp.StateUpdateIdle)
		v, ok := idle.Value.As[acp.IdleStateUpdateEndTurn]()
		if got, has := protocol.Answer(v); !ok || !has || got != answer {
			t.Fatalf("answer of %+v = %q (%v), want %q", end.Update, got, has, answer)
		}
	}
	if _, has := protocol.Answer(acp.IdleStateUpdateEndTurn{}); has {
		t.Fatal("an end_turn without _meta has an answer")
	}
	if protocol.StateOf(protocol.AgentMessage("m", "x")) != nil {
		t.Fatal("a message has a state")
	}
}

func TestNoticeCode(t *testing.T) {
	e, _ := roundTrip(t, protocol.NewEvent("", protocol.Notice(acp.NoticeSeverityError, protocol.NoticeInputDropped, "not sent")))
	n, ok := e.Update.As[acp.SessionUpdateNotice]()
	if !ok || protocol.NoticeCode(n) != protocol.NoticeInputDropped || n.Title != "not sent" {
		t.Fatalf("notice = %+v", e.Update)
	}
	if u, _ := protocol.Notice(acp.NoticeSeverityInfo, "", "plain").As[acp.SessionUpdateNotice](); u.Meta != nil {
		t.Fatalf("notice without a code has _meta %v", u.Meta)
	}
}

func TestLifecycleOf(t *testing.T) {
	code := 1
	want := protocol.Lifecycle{Kind: protocol.LifecycleExited, Ref: &protocol.SessionRef{Kind: protocol.KindCodex, NativeID: "th_1"}, ExitCode: &code, Reason: "crash"}
	e, _ := roundTrip(t, protocol.NewEvent("", want.Update()))
	got, ok := protocol.LifecycleOf(e.Update)
	if !ok || !reflect.DeepEqual(got, want) {
		t.Fatalf("lifecycle = %+v (%v), want %+v", got, ok, want)
	}
	foreign := acp.NewSessionUpdate(acp.SessionUpdateCustom{SessionUpdate: "_example/new"})
	if _, ok := protocol.LifecycleOf(foreign); ok {
		t.Fatal("a foreign custom update is a lifecycle update")
	}
}

func TestText(t *testing.T) {
	content := []acp.ContentBlock{
		acp.NewContentBlock(acp.ContentBlockText{Text: "a"}),
		acp.NewContentBlock(acp.ContentBlockImage{MIMEType: "image/png", Data: "YWJj"}),
		acp.NewContentBlock(acp.ContentBlockText{Text: "b"}),
	}
	if got := protocol.Text(content); got != "ab" {
		t.Fatalf("Text = %q, want ab", got)
	}
}
