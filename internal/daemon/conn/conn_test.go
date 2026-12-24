package conn

import (
	"context"
	"encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/austiecodes/solax/internal/acprpc"
	"github.com/austiecodes/solax/internal/daemon/supervisor"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/protocol"
)

func short(t *testing.T) {
	t.Helper()
	hb, rt := heartbeatEvery, readTimeout
	heartbeatEvery, readTimeout = 50*time.Millisecond, 300*time.Millisecond
	t.Cleanup(func() { heartbeatEvery, readTimeout = hb, rt })
}

func server(t *testing.T, live bool, closed chan<- websocket.StatusCode) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		defer ws.CloseNow()
		if !live {
			_, _, _ = ws.Read(r.Context())
			return
		}
		if err := ws.Write(r.Context(), websocket.MessageText, []byte(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":2,"info":{"name":"test","version":"1"}}}`)); err != nil {
			return
		}
		for {
			if _, _, err := ws.Read(r.Context()); err != nil {
				closed <- websocket.CloseStatus(err)
				return
			}
		}
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func newConn(url string) *Conn {
	hello := func(context.Context) protocol.MachineInfo { return protocol.MachineInfo{} }
	return New(url, "tok", hello, nil)
}

func TestDeadLinkEnds(t *testing.T) {
	short(t)
	c := newConn(server(t, false, nil))
	errc := make(chan error, 1)
	go func() { errc <- c.session(t.Context(), supervisor.New(t.Context(), supervisor.Config{})) }()
	select {
	case err := <-errc:
		if err == nil {
			t.Fatal("session ended without an error")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("session on a dead link did not end")
	}
}

func TestLiveLinkStays(t *testing.T) {
	short(t)
	closed := make(chan websocket.StatusCode, 1)
	c := newConn(server(t, true, closed))
	ctx, cancel := context.WithCancel(context.Background())
	errc := make(chan error, 1)
	go func() { errc <- c.session(ctx, supervisor.New(ctx, supervisor.Config{})) }()
	select {
	case err := <-errc:
		t.Fatalf("live session ended: %v", err)
	case <-time.After(3 * readTimeout):
	}
	if !c.Connected() {
		t.Fatal("not connected")
	}
	cancel()
	select {
	case code := <-closed:
		if code != websocket.StatusGoingAway {
			t.Fatalf("close code = %d, want %d", code, websocket.StatusGoingAway)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("server saw no close")
	}
	<-errc
}

func TestMergeLiveEvent(t *testing.T) {
	a := protocol.NewEvent("turn_1", protocol.MessageChunk("msg_1", "hel"))
	a.SessionID, a.Seq = "ses_1", 1
	b := protocol.NewEvent("turn_1", protocol.MessageChunk("msg_1", "lo"))
	b.SessionID, b.Seq = "ses_1", 2
	merged, ok := mergeLiveEvent(&a, b)
	if !ok || merged.Seq != 2 {
		t.Fatalf("merge = %+v, %v", merged, ok)
	}
	if got := protocol.Text([]acp.ContentBlock{merged.Update.(acp.SessionUpdateAgentMessageChunk).Content}); got != "hello" {
		t.Fatalf("merged text = %q, want hello", got)
	}
	other := protocol.NewEvent("turn_1", protocol.MessageChunk("msg_2", "!"))
	other.SessionID, other.Seq = "ses_1", 3
	if _, ok := mergeLiveEvent(&merged, other); ok {
		t.Fatal("merged chunks from different messages")
	}
}

type blockingFrameWriter struct {
	mu          sync.Mutex
	frames      [][]byte
	firstStart  chan struct{}
	release     chan struct{}
	written     chan struct{}
	failOnWrite int
	writes      int
}

func (w *blockingFrameWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	w.writes++
	n := w.writes
	fail := w.failOnWrite > 0 && n == w.failOnWrite
	firstStart := w.firstStart
	release := w.release
	w.mu.Unlock()
	if n == 1 && firstStart != nil {
		close(firstStart)
	}
	if n == 1 && release != nil {
		<-release
	}
	if fail {
		return 0, errors.New("write failed")
	}
	cp := append([]byte(nil), p...)
	w.mu.Lock()
	w.frames = append(w.frames, cp)
	w.mu.Unlock()
	if w.written != nil {
		select {
		case w.written <- struct{}{}:
		default:
		}
	}
	return len(p), nil
}

func (w *blockingFrameWriter) snapshot() [][]byte {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := make([][]byte, len(w.frames))
	copy(out, w.frames)
	return out
}

func TestSendPreservesChunksWhileHeadInFlight(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	pr, pw := io.Pipe()
	defer pw.Close()

	writer := &blockingFrameWriter{
		firstStart: make(chan struct{}),
		release:    make(chan struct{}),
		written:    make(chan struct{}, 16),
	}
	peer := acprpc.NewPeer(pr, writer)
	served := make(chan error, 1)
	go func() { served <- peer.Serve(ctx, nil, nil) }()

	c := newConn("http://example.invalid")
	c.connected.Store(true)
	loopDone := make(chan error, 1)
	go func() { loopDone <- c.writeLoop(ctx, peer) }()

	chunk := func(seq uint64, text string) protocol.Event {
		ev := protocol.NewEvent("turn_1", protocol.MessageChunk("msg_1", text))
		ev.SessionID, ev.Seq = "ses_1", seq
		return ev
	}
	doneEv := protocol.NewEvent("turn_1", protocol.AgentMessage("msg_1", "`buibui-1815` 本地 `8bb3110`"))
	doneEv.SessionID, doneEv.Seq = "ses_1", 5

	if err := c.Send(ctx, chunk(1, "`buib")); err != nil {
		t.Fatal(err)
	}
	select {
	case <-writer.firstStart:
	case <-time.After(2 * time.Second):
		t.Fatal("first write did not start")
	}

	// Send additional chunks while queue[0] is in flight.
	for i, part := range []string{"ui-1815` ", "本地 `8", "bb3110`"} {
		if err := c.Send(ctx, chunk(uint64(i+2), part)); err != nil {
			t.Fatal(err)
		}
	}
	if err := c.Send(ctx, doneEv); err != nil {
		t.Fatal(err)
	}
	for i, part := range []string{"think ", "step"} {
		ev := protocol.NewEvent("turn_1", protocol.ThoughtChunk("th_1", part))
		ev.SessionID, ev.Seq = "ses_1", uint64(6+i)
		if err := c.Send(ctx, ev); err != nil {
			t.Fatal(err)
		}
	}

	close(writer.release)

	deadline := time.After(2 * time.Second)
	var frames [][]byte
	for {
		frames = writer.snapshot()
		if len(frames) >= 4 {
			break
		}
		select {
		case <-writer.written:
		case <-deadline:
			t.Fatalf("only received %d frames: %q", len(frames), frames)
		}
	}

	var streamed, thought strings.Builder
	var chunkFrames, thoughtFrames int
	var sawDone bool
	for _, raw := range frames {
		msg, bad := acprpc.Decode(raw)
		if bad != nil {
			t.Fatalf("decode %q: %v", raw, bad)
		}
		var ev protocol.Event
		if err := json.Unmarshal(msg.Params, &ev); err != nil {
			t.Fatalf("unmarshal event %q: %v", msg.Params, err)
		}
		switch u := ev.Update.(type) {
		case acp.SessionUpdateAgentMessageChunk:
			chunkFrames++
			streamed.WriteString(protocol.Text([]acp.ContentBlock{u.Content}))
		case acp.SessionUpdateAgentThoughtChunk:
			thoughtFrames++
			thought.WriteString(protocol.Text([]acp.ContentBlock{u.Content}))
		case acp.SessionUpdateAgentMessage:
			sawDone = true
		}
	}
	if got, want := streamed.String(), "`buibui-1815` 本地 `8bb3110`"; got != want {
		t.Fatalf("streamed text = %q, want %q", got, want)
	}
	if chunkFrames != 2 {
		t.Fatalf("chunk frames = %d, want 2 (in-flight head + coalesced tail)", chunkFrames)
	}
	if got, want := thought.String(), "think step"; got != want || thoughtFrames != 1 {
		t.Fatalf("thought = %q in %d frames, want %q in 1 frame", got, thoughtFrames, want)
	}
	if !sawDone {
		t.Fatal("missing final agent message")
	}

	cancel()
	_ = pw.Close()
	<-loopDone
	<-served
}

func TestWriteLoopFailureClearsSendingState(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	pr, pw := io.Pipe()
	defer pw.Close()

	writer := &blockingFrameWriter{failOnWrite: 1}
	peer := acprpc.NewPeer(pr, writer)
	served := make(chan error, 1)
	go func() { served <- peer.Serve(ctx, nil, nil) }()

	c := newConn("http://example.invalid")
	c.connected.Store(true)

	ev1 := protocol.NewEvent("turn_1", protocol.MessageChunk("msg_1", "a"))
	ev1.SessionID, ev1.Seq = "ses_1", 1
	if err := c.Send(ctx, ev1); err != nil {
		t.Fatal(err)
	}
	if err := c.writeLoop(ctx, peer); err == nil {
		t.Fatal("expected writeLoop error on failed write")
	}
	_ = pw.Close()
	<-served

	// After a failed write, queue[0] is no longer in flight and may coalesce with new chunks.
	ev2 := protocol.NewEvent("turn_1", protocol.MessageChunk("msg_1", "b"))
	ev2.SessionID, ev2.Seq = "ses_1", 2
	if err := c.Send(ctx, ev2); err != nil {
		t.Fatal(err)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.queue) != 1 {
		t.Fatalf("queue len = %d, want 1", len(c.queue))
	}
	got := protocol.Text([]acp.ContentBlock{c.queue[0].event.Update.(acp.SessionUpdateAgentMessageChunk).Content})
	if got != "ab" {
		t.Fatalf("queued text = %q, want ab", got)
	}
}
