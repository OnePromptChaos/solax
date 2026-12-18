package proc

import (
	"context"
	"io"
	"testing"
	"time"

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

func TestStopKillsStuckProcess(t *testing.T) {
	p, err := Start(Config{Binary: "sh", Args: []string{"-c", "trap '' TERM; sleep 30"}})
	if err != nil {
		t.Fatal(err)
	}
	go func() { _, _ = io.Copy(io.Discard, p.Stdout); _, _ = p.Wait() }()
	start := time.Now()
	if err := p.Stop(context.Background(), 200*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Fatalf("Stop took %v", d)
	}
}
