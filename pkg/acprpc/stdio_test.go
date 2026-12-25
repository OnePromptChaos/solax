package acprpc

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	acp "github.com/austiecodes/solax/pkg/acp/v2"
)

func peerPipe(t *testing.T) (*Peer, net.Conn) {
	t.Helper()
	a, b := net.Pipe()
	t.Cleanup(func() {
		a.Close()
		b.Close()
	})
	for _, conn := range []net.Conn{a, b} {
		if err := conn.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	return NewPeer(a, a), b
}

func TestPeerReverseCall(t *testing.T) {
	client, conn := peerPipe(t)
	agent := NewPeer(conn, conn)
	var notices []string
	go client.Serve(t.Context(), func(ctx context.Context, m Message) (any, *Error) {
		if string(m.ID) != "1" || m.Method != "reverse" {
			t.Errorf("reverse request = %+v", m)
		}
		return map[string]string{"value": "done"}, nil
	}, func(m Message) error {
		notices = append(notices, m.Method)
		return nil
	})
	type result struct {
		Value string `json:"value"`
	}
	go agent.Serve(t.Context(), func(ctx context.Context, m Message) (any, *Error) {
		if string(m.ID) != "1" || m.Method != "start" {
			t.Errorf("start request = %+v", m)
		}
		var out result
		if err := agent.Call(ctx, "reverse", nil, &out); err != nil {
			t.Error(err)
		}
		for _, method := range []string{"first", "second"} {
			if err := agent.Notify(method, nil); err != nil {
				t.Error(err)
			}
		}
		return out, nil
	}, nil)
	var out result
	if err := client.Call(t.Context(), "start", nil, &out); err != nil || out.Value != "done" {
		t.Fatalf("start = %+v, %v", out, err)
	}
	if !slices.Equal(notices, []string{"first", "second"}) {
		t.Fatalf("notifications = %v", notices)
	}
}

func TestPeerConcurrentCalls(t *testing.T) {
	a, conn := peerPipe(t)
	b := NewPeer(conn, conn)
	type input struct {
		N int `json:"n"`
	}
	echo := func(_ context.Context, m Message) (any, *Error) { return m.Params, nil }
	go a.Serve(t.Context(), echo, nil)
	go b.Serve(t.Context(), echo, nil)
	var calls sync.WaitGroup
	for i := range 220 {
		for _, p := range []*Peer{a, b} {
			calls.Go(func() {
				var out input
				err := p.Call(t.Context(), "echo", input{i}, &out)
				if err != nil || out.N != i {
					t.Errorf("echo(%d) = %d, %v", i, out.N, err)
				}
			})
		}
	}
	calls.Wait()
}

func TestPeerCancelBlockedCall(t *testing.T) {
	a, conn := peerPipe(t)
	b := NewPeer(conn, conn)
	started, stopped := make(chan struct{}), make(chan struct{})
	go a.Serve(t.Context(), nil, nil)
	go b.Serve(t.Context(), func(ctx context.Context, m Message) (any, *Error) {
		if m.Method == "wait" {
			close(started)
			<-ctx.Done()
			close(stopped)
		}
		return nil, nil
	}, nil)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	wait, stop := context.WithCancel(ctx)
	defer stop()
	done := make(chan error, 1)
	go func() { done <- a.Call(wait, "wait", nil, nil) }()
	select {
	case <-started:
	case err := <-done:
		t.Fatalf("wait returned early: %v", err)
	}
	if err := a.Call(ctx, "status", nil, nil); err != nil {
		t.Fatal(err)
	}
	stop()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("wait = %v", err)
	}
	select {
	case <-stopped:
	case <-ctx.Done():
		t.Fatal("peer did not cancel the handler")
	}
	if err := a.Call(ctx, "status", nil, nil); err != nil {
		t.Fatal(err)
	}
	err := b.Call(ctx, "unknown", nil, nil)
	if e, ok := errors.AsType[*Error](err); !ok || e.Code != acp.ErrorCodeMethodNotFound {
		t.Fatalf("unknown method = %v", err)
	}
}

func TestPeerRequestErrors(t *testing.T) {
	p, conn := peerPipe(t)
	go p.Serve(t.Context(), func(ctx context.Context, m Message) (any, *Error) {
		<-ctx.Done()
		return nil, nil
	}, nil)
	reader := bufio.NewReader(conn)
	for _, tc := range []struct {
		request string
		code    acp.ErrorCode
	}{
		{`{"jsonrpc":"2.0","id":"r1","method":"wait","params":[]}`, acp.ErrorCodeInvalidParams},
		{`{"jsonrpc":"2.0","id":"\u00721","method":"wait"}
{"jsonrpc":"2.0","method":"$/cancel_request","params":{"requestId":"r1"}}`, acp.ErrorCodeRequestCancelled},
	} {
		if _, err := fmt.Fprintln(conn, tc.request); err != nil {
			t.Fatal(err)
		}
		data, err := reader.ReadBytes('\n')
		if err != nil {
			t.Fatal(err)
		}
		m, bad := Decode(data)
		if bad != nil || string(m.ID) != `"r1"` || m.Err == nil || m.Err.Code != tc.code {
			t.Fatalf("response = %s, want error %d", data, tc.code)
		}
	}
}

func TestPeerCancelAcceptedPrompt(t *testing.T) {
	p, conn := peerPipe(t)
	accepted := make(chan struct{})
	go p.Serve(t.Context(), func(ctx context.Context, m Message) (any, *Error) {
		close(accepted)
		<-ctx.Done()
		return acp.PromptResponse{MessageID: "accepted"}, nil
	}, nil)
	if _, err := fmt.Fprintln(conn, `{"jsonrpc":"2.0","id":1,"method":"session/prompt"}`); err != nil {
		t.Fatal(err)
	}
	<-accepted
	if _, err := fmt.Fprintln(conn, `{"jsonrpc":"2.0","method":"$/cancel_request","params":{"requestId":1}}`); err != nil {
		t.Fatal(err)
	}
	data, err := bufio.NewReader(conn).ReadBytes('\n')
	if err != nil {
		t.Fatal(err)
	}
	m, bad := Decode(data)
	if bad != nil || string(m.Result) != `{"messageId":"accepted"}` {
		t.Fatalf("prompt response = %s", data)
	}
}

func TestPeerSessionStopsEarlierPrompts(t *testing.T) {
	p, conn := peerPipe(t)
	started := make(chan context.Context)
	go p.Serve(t.Context(), func(ctx context.Context, m Message) (any, *Error) {
		if m.Method == acp.AgentMethodsSessionPrompt {
			started <- ctx
		}
		<-ctx.Done()
		return nil, nil
	}, nil)
	prompt := func(id int, session string) context.Context {
		t.Helper()
		_, err := fmt.Fprintf(conn, `{"jsonrpc":"2.0","id":%d,"method":"session/prompt","params":{"sessionId":%q}}`+"\n", id, session)
		if err != nil {
			t.Fatal(err)
		}
		return <-started
	}
	first, other := prompt(1, "a"), prompt(2, "b")
	if _, err := fmt.Fprintln(conn, `{"jsonrpc":"2.0","method":"session/cancel","params":{"sessionId":"a"}}`); err != nil {
		t.Fatal(err)
	}
	later := prompt(3, "a")
	if first.Err() == nil || other.Err() != nil || later.Err() != nil {
		t.Fatal("session/cancel must stop only earlier prompts for the same session")
	}
	if _, err := fmt.Fprintln(conn, `{"jsonrpc":"2.0","id":4,"method":"session/close","params":{"sessionId":"a"}}`); err != nil {
		t.Fatal(err)
	}
	if prompt(5, "b").Err() != nil || later.Err() == nil || other.Err() != nil {
		t.Fatal("session/close must stop the remaining prompt for that session")
	}
}

func TestPeerBadFrames(t *testing.T) {
	for _, tc := range []struct {
		input string
		code  acp.ErrorCode
	}{
		{"{\n", acp.ErrorCodeParseError},
		{"{}\n", acp.ErrorCodeInvalidRequest},
	} {
		p := NewPeer(strings.NewReader(tc.input), io.Discard)
		err := p.Serve(t.Context(), nil, nil)
		if e, ok := errors.AsType[*Error](err); !ok || e.Code != tc.code {
			t.Fatalf("input %q: %v", tc.input, err)
		}
	}
	large := strings.Repeat("x", maxFrameSize+1)
	p := NewPeer(strings.NewReader(large+"\n"), io.Discard)
	if err := p.Serve(t.Context(), nil, nil); !errors.Is(err, bufio.ErrTooLong) {
		t.Fatalf("oversize input = %v", err)
	}
	p = NewPeer(strings.NewReader(""), io.Discard)
	if err := p.Notify("large", map[string]string{"data": large}); err == nil {
		t.Fatal("accepted oversize notification")
	}
}

func TestPeerDisconnectDuringFrame(t *testing.T) {
	const partial = `{"jsonrpc":"2.0","method":"session/update","params":{`
	p := NewPeer(strings.NewReader(partial), io.Discard)
	if err := p.Serve(t.Context(), nil, nil); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("truncated frame: %v", err)
	}
}

func TestPeerDisconnect(t *testing.T) {
	p, conn := peerPipe(t)
	stopped := make(chan struct{})
	served := make(chan error, 1)
	go func() {
		served <- p.Serve(t.Context(), func(ctx context.Context, m Message) (any, *Error) {
			<-ctx.Done()
			close(stopped)
			return nil, nil
		}, nil)
	}()
	if _, err := fmt.Fprintln(conn, `{"jsonrpc":"2.0","id":1,"method":"wait"}`); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- p.Call(t.Context(), "reverse", nil, nil) }()
	if _, err := bufio.NewReader(conn).ReadBytes('\n'); err != nil {
		t.Fatal(err)
	}
	conn.Close()
	for _, err := range []error{<-served, <-done, p.Notify("late", nil)} {
		if !errors.Is(err, io.EOF) {
			t.Fatalf("disconnect = %v", err)
		}
	}
	select {
	case <-stopped:
	default:
		t.Fatal("handler did not stop on disconnect")
	}
}

func TestPeerHandlerLimitAndDrain(t *testing.T) {
	p, conn := peerPipe(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	stopped := make(chan struct{}, maxRequests)
	done := make(chan error, 1)
	go func() {
		done <- p.Serve(ctx, func(ctx context.Context, m Message) (any, *Error) {
			<-ctx.Done()
			stopped <- struct{}{}
			return nil, nil
		}, nil)
	}()
	for i := range maxRequests + 1 {
		if _, err := fmt.Fprintf(conn, "{\"jsonrpc\":\"2.0\",\"id\":%d,\"method\":\"wait\"}\n", i); err != nil {
			t.Fatal(err)
		}
	}
	data, err := bufio.NewReader(conn).ReadBytes('\n')
	if err != nil {
		t.Fatal(err)
	}
	m, bad := Decode(data)
	if bad != nil || string(m.ID) != fmt.Sprint(maxRequests) || m.Err == nil || m.Err.Code != AgentBusy {
		t.Fatalf("busy response = %s", data)
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) || len(stopped) != maxRequests {
		t.Fatalf("Serve = %v, stopped %d handlers", err, len(stopped))
	}
}

func TestPeerCancelBlockedWriter(t *testing.T) {
	p, conn := peerPipe(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	started := make(chan struct{}, 2)
	done := make(chan error, 1)
	go func() {
		done <- p.Serve(ctx, func(ctx context.Context, m Message) (any, *Error) {
			started <- struct{}{}
			if m.Method == "call" {
				_ = p.Call(t.Context(), "reverse", nil, nil)
			} else {
				_ = p.Notify("update", nil)
			}
			return nil, nil
		}, nil)
	}()
	if _, err := fmt.Fprintln(conn, `{"jsonrpc":"2.0","id":1,"method":"call"}
{"jsonrpc":"2.0","id":2,"method":"notify"}`); err != nil {
		t.Fatal(err)
	}
	<-started
	<-started
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Serve = %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Serve did not release blocked writes")
	}
}

func TestPeerWriteFailure(t *testing.T) {
	r, w := io.Pipe()
	defer r.Close()
	defer w.Close()
	broken, out := io.Pipe()
	broken.Close()
	defer out.Close()
	p := NewPeer(r, out)
	done := make(chan error, 1)
	go func() { done <- p.Serve(t.Context(), nil, nil) }()
	for _, err := range []error{p.Notify("update", nil), <-done, p.Call(t.Context(), "late", nil, nil)} {
		if !errors.Is(err, io.ErrClosedPipe) {
			t.Fatalf("write failure = %v", err)
		}
	}
}
