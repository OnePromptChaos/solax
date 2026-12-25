package codex

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"testing"
	"time"

	"github.com/austiecodes/solax/internal/agent/proc"
)

func TestPeerRoundTrip(t *testing.T) {
	left, right := net.Pipe()
	defer left.Close()
	defer right.Close()
	a := &session{peer: newPeer(left, left), log: proc.SessionDir{}.Log()}
	b := &session{peer: newPeer(right, right), log: proc.SessionDir{}.Log(), kick: make(chan struct{}, 1)}
	go a.readMessages()
	go b.readMessages()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	var out struct{ Decision string }
	if err := a.peer.call(ctx, "item/fileChange/requestApproval", nil, &out); err != nil || out.Decision != "acceptForSession" {
		t.Fatalf("a to b = %+v, %v", out, err)
	}
	if err := b.peer.call(ctx, "applyPatchApproval", nil, &out); err != nil || out.Decision != "approved_for_session" {
		t.Fatalf("b to a = %+v, %v", out, err)
	}
	err := a.peer.call(ctx, "unknown", nil, nil)
	if re, ok := errors.AsType[*rpcError](err); !ok || re.Code != -32601 {
		t.Fatalf("unknown method returned %v, want RPC error -32601", err)
	}
	if err := a.peer.notify("skills/changed", nil); err != nil {
		t.Fatal(err)
	}
	select {
	case <-b.kick:
	case <-ctx.Done():
		t.Fatal("missing skills notification")
	}
}

func TestPeerCloseFailsCalls(t *testing.T) {
	local, remote := net.Pipe()
	defer local.Close()
	defer remote.Close()
	s := &session{peer: newPeer(local, local)}
	go s.readMessages()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- s.peer.call(ctx, "pending", nil, nil) }()
	if err := remote.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	var req rpcMessage
	if err := json.NewDecoder(remote).Decode(&req); err != nil || req.Method != "pending" {
		t.Fatalf("request = %+v, %v", req, err)
	}
	remote.Close()
	if err := <-done; !errors.Is(err, errPeerClosed) {
		t.Fatalf("call = %v, want errPeerClosed", err)
	}
}
