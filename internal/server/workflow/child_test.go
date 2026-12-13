package workflow

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/austiecodes/solax/internal/acprpc"
	"github.com/austiecodes/solax/internal/workflowrpc"
	"github.com/austiecodes/solax/internal/workflowrunner"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
)

func TestMain(m *testing.M) {
	if workflowrunner.RunCommand() {
		return
	}
	m.Run()
}

func TestChildProcess(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	t.Setenv("SOLAX_TOKEN", "test-client-credential")
	t.Setenv("SOLAX_SECRET", "test-server-secret")
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	rn := &run{id: "run"}
	c, err := startChild(ctx, rn)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		c.close()
		if state := c.cmd.ProcessState; state == nil || !state.Success() {
			t.Errorf("runner exit: %v", state)
		}
		if _, err := os.Stat(c.cmd.Dir); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("private dir after close: %v", err)
		}
	}()
	if c.cmd.Process.Pid == os.Getpid() {
		t.Fatal("script runs in server process")
	}
	if c.cmd.Env == nil || strings.Contains(strings.Join(c.cmd.Env, "\n"), "SOLAX_") {
		t.Fatal("runner inherits server configuration")
	}
	info, err := os.Stat(c.cmd.Dir)
	if err != nil || !info.IsDir() {
		t.Fatalf("working directory: %v, %v", info, err)
	}
	p := workflowrpc.Program{
		RunID:    rn.id,
		Deadline: time.Now().UTC().Add(time.Minute),
		Source: `export const meta = {name:"pure-go",description:"Check TypeScript"};
export async function run(wf, args: {values:number[]}) {
  return [args.values.reduce((sum, value) => sum + value, 0), null];
}`,
		Args: json.RawMessage(`{"values":[2,3]}`),
	}
	meta, err := c.setup(ctx, p)
	if err != nil || meta.Name != "pure-go" {
		t.Fatalf("setup: %+v, %v", meta, err)
	}
	raw, err := c.execute(ctx, rn)
	if err != nil || string(raw) != "[5,null]" {
		t.Fatalf("result: %s, %v", raw, err)
	}
}

func TestWorkflowResultRequiresLiveTurn(t *testing.T) {
	result := make(chan completion, 2)
	u := updates{rn: &run{child: &childProcess{session: "private"}}, result: result}
	send := func(session, body string) error {
		params := `{"sessionId":` + strconv.Quote(session) + `,"update":` + body + `}`
		return u.receive(t.Context(), acprpc.Message{Method: acp.ClientMethodsSessionUpdate, Params: []byte(params)})
	}
	const running = `{"sessionUpdate":"state_update","state":"running"}`
	const idle = `{"sessionUpdate":"state_update","state":"idle","stopReason":"end_turn","_meta":{"solax.dev/result":null}}`
	if err := send("other", running); err == nil {
		t.Fatal("accepted another session")
	}
	if err := send("private", idle); err != nil || len(result) != 0 {
		t.Fatalf("initial snapshot completed run: %v", err)
	}
	if err := send("private", `{"sessionUpdate":"user_message","messageId":"p"}`); err != nil {
		t.Fatal(err)
	}
	if err := send("private", running); err != nil {
		t.Fatal(err)
	}
	if err := send("private", `{"sessionUpdate":"state_update","state":"idle","stopReason":"end_turn"}`); err == nil {
		t.Fatal("accepted missing result")
	}
	for range 2 {
		if err := send("private", idle); err != nil {
			t.Fatal(err)
		}
	}
	if len(result) != 1 {
		t.Fatalf("got %d results", len(result))
	}
	if out := <-result; out.message != "p" || string(out.value) != "null" || out.err != nil {
		t.Fatalf("completion: %+v", out)
	}
}

func TestChildNegotiationPrecedesScript(t *testing.T) {
	for _, ext := range []string{"{}", `{"solax.dev/workflow":{"version":1}}`} {
		t.Run(ext, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			response := `{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":2,"info":{"name":"runner","version":"dev"},"capabilities":{"session":{},"_meta":` + ext + `}}}` + "\n"
			client, agent := net.Pipe()
			defer client.Close()
			defer agent.Close()
			c := childProcess{peer: acprpc.NewPeer(client, client)}
			go c.peer.Serve(ctx, nil, nil)
			done := make(chan error, 1)
			go func() {
				_, err := c.setup(ctx, workflowrpc.Program{Source: "private source"})
				done <- err
			}()
			if err := agent.SetDeadline(time.Now().Add(time.Second)); err != nil {
				t.Fatal(err)
			}
			req, err := bufio.NewReader(agent).ReadString('\n')
			if err != nil || !strings.Contains(req, "initialize") || strings.Contains(req, "private source") {
				t.Fatalf("initialize: %q, %v", req, err)
			}
			if _, err := agent.Write([]byte(response)); err != nil {
				t.Fatal(err)
			}
			if err := <-done; err == nil || !strings.Contains(err.Error(), "incompatible") {
				t.Fatalf("setup: %v", err)
			}
		})
	}
}
