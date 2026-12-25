package agent

import (
	"testing"

	"github.com/austiecodes/solax/pkg/protocol"
)

func TestEmitterOrderAndNoBlock(t *testing.T) {
	e := NewEmitter("ses_1")
	for range 10000 {
		e.Emit(protocol.NewEvent("turn", protocol.MessageChunk("msg", "x")))
	}
	e.Close()
	e.Emit(protocol.NewEvent("", protocol.Running("")))
	var n uint64
	for ev := range e.Events() {
		n++
		if ev.Seq != n || ev.SessionID != "ses_1" || ev.At.IsZero() {
			t.Fatalf("event %d = seq %d session %q", n, ev.Seq, ev.SessionID)
		}
	}
	if n != 10000 {
		t.Fatalf("got %d events, want 10000", n)
	}
}
