package protocol_test

import (
	"encoding/json"
	"reflect"
	"slices"
	"testing"

	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/protocol"
)

func TestInputRoundTrip(t *testing.T) {
	img := acp.ContentBlockImage{MIMEType: "image/png", Data: "YWJj"}
	in := protocol.Input{Mode: protocol.ModeFollowUp, Reminders: []string{"[status] idle"}, PromptRequest: protocol.Prompt("look", "bat_1", img)}
	in.SessionID = "ses_1"
	data, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	if err := acp.Validate[acp.PromptRequest](data); err != nil {
		t.Fatalf("invalid ACP prompt: %v: %s", err, data)
	}
	var got protocol.Input
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if got.Mode != in.Mode || !slices.Equal(got.Reminders, in.Reminders) || got.SessionID != "ses_1" || got.Ref() != "bat_1" {
		t.Fatalf("decoded %s as %+v", data, got)
	}
	if got.Text() != "look" || !reflect.DeepEqual(got.Images(), []acp.ContentBlockImage{img}) {
		t.Fatalf("prompt of %s = %q %+v", data, got.Text(), got.Images())
	}
	if got.Meta != nil {
		t.Fatalf("routing stays in _meta after decode: %v", got.Meta)
	}
}

func TestInterruptIsCancel(t *testing.T) {
	in := protocol.Input{Mode: protocol.ModeInterrupt}
	in.SessionID = "ses_1"
	data, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	if err := acp.Validate[acp.CancelSessionNotification](data); err != nil {
		t.Fatalf("invalid ACP cancel: %v: %s", err, data)
	}
	var got protocol.Input
	if err := json.Unmarshal(data, &got); err != nil || got.Mode != protocol.ModeInterrupt || got.SessionID != "ses_1" {
		t.Fatalf("decoded %s as %+v (%v)", data, got, err)
	}
}

func TestInputRef(t *testing.T) {
	var in protocol.Input
	if in.Ref() != "" {
		t.Fatal("zero input has a ref")
	}
	in.SetRef("bat_2")
	if in.Ref() != "bat_2" {
		t.Fatalf("Ref = %q, want bat_2", in.Ref())
	}
	in.SetRef("")
	if in.IdempotencyKey != nil {
		t.Fatal("empty ref keeps the idempotency key")
	}
}

func TestInputRejectsBadPrompts(t *testing.T) {
	for _, data := range []string{
		`{"sessionId":"s","prompt":[]}`,
		`{"sessionId":"s","prompt":[null]}`,
		`{"sessionId":"s","prompt":[{"type":"text","text":"a","text":"b"}]}`,
		`{"sessionId":"s","prompt":[{"type":"resource_link","name":"a","uri":"file:///a"}]}`,
	} {
		var in protocol.Input
		if err := json.Unmarshal([]byte(data), &in); err == nil {
			t.Errorf("decoded %s", data)
		}
	}
}
