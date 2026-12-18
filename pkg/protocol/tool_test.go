package protocol_test

import (
	"reflect"
	"testing"

	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/acp/v2/optional"
	"github.com/austiecodes/solax/pkg/protocol"
)

func TestToolMeta(t *testing.T) {
	if m := (protocol.ToolMeta{}).Meta(); !m.IsZero() {
		t.Fatalf("zero ToolMeta has _meta %v", m)
	}
	exit := 0
	want := protocol.ToolMeta{Class: protocol.ToolSubagent, ExitCode: &exit, Parent: "c0"}
	e, _ := roundTrip(t, protocol.NewEvent("", acp.SessionUpdateToolCallUpdate{ToolCallID: "c1", Meta: want.Meta()}))
	call, _ := e.Update.(acp.SessionUpdateToolCallUpdate)
	if got := protocol.ToolMetaOf(call); !reflect.DeepEqual(got, want) {
		t.Fatalf("ToolMetaOf = %+v, want %+v", got, want)
	}
	if got := protocol.ToolMetaOf(acp.SessionUpdateToolCallUpdate{ToolCallID: "c2"}); !reflect.DeepEqual(got, protocol.ToolMeta{}) {
		t.Fatalf("ToolMetaOf without _meta = %+v, want zero", got)
	}
}

func TestMergeToolCall(t *testing.T) {
	exit := 1
	start := acp.SessionUpdateToolCallUpdate{
		ToolCallID: "c1",
		Name:       optional.Of("bash"),
		Title:      optional.Of("Run tests"),
		Kind:       optional.Of(acp.ToolKindExecute),
		Status:     optional.Of(acp.ToolCallStatusInProgress),
		RawInput:   []byte(`{"command":"go test"}`),
		Meta:       optional.Of(acp.Meta{"example.org/key": []byte(`1`)}),
	}
	end := acp.SessionUpdateToolCallUpdate{
		ToolCallID: "c1",
		Title:      optional.Null[string](),
		Status:     optional.Of(acp.ToolCallStatusFailed),
		Content:    protocol.ToolOutput("FAIL"),
		Meta:       protocol.ToolMeta{ExitCode: &exit}.Meta(),
	}
	got := protocol.MergeToolCall(start, end)
	if got.Name.Or("") != "bash" || got.Kind.Or("") != acp.ToolKindExecute || string(got.RawInput) != `{"command":"go test"}` {
		t.Fatalf("merge lost members that the update left out: %+v", got)
	}
	if !got.Title.IsNull() || got.Status.Or("") != acp.ToolCallStatusFailed || protocol.ToolText(got.Content.Or(nil)) != "FAIL" {
		t.Fatalf("merge did not take the members that the update set: %+v", got)
	}
	meta := got.Meta.Or(nil)
	if string(meta["example.org/key"]) != `1` || *protocol.ToolMetaOf(got).ExitCode != 1 {
		t.Fatalf("merged _meta = %v, want both keys", meta)
	}
	if len(start.Meta.Or(nil)) != 1 {
		t.Fatalf("merge changed the _meta of its input: %v", start.Meta.Or(nil))
	}
	removed := protocol.MergeToolCall(got, acp.SessionUpdateToolCallUpdate{ToolCallID: "c1", Meta: optional.Of(acp.Meta{"example.org/key": []byte("null")})})
	if _, ok := removed.Meta.Or(nil)["example.org/key"]; ok || len(removed.Meta.Or(nil)) != 1 || len(got.Meta.Or(nil)) != 2 {
		t.Fatalf("null patch did not remove only one key: %+v", removed.Meta)
	}
	cleared := protocol.MergeToolCall(got, acp.SessionUpdateToolCallUpdate{ToolCallID: "c1", Meta: optional.Null[acp.Meta]()})
	if !cleared.Meta.IsNull() {
		t.Fatalf("null _meta did not clear it: %+v", cleared.Meta)
	}
}

func TestToolText(t *testing.T) {
	content := []acp.ToolCallContent{
		acp.ToolCallContentContent{Content: acp.ContentBlockText{Text: "a"}},
		protocol.FileDiff(acp.DiffChangeAdd{Path: "/x"}, ""),
		acp.ToolCallContentContent{Content: acp.ContentBlockText{Text: "b"}},
	}
	if got := protocol.ToolText(content); got != "ab" {
		t.Fatalf("ToolText = %q, want ab", got)
	}
}
