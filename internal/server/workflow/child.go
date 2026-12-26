package workflow

import (
	"context"
	"crypto/rand"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/austiecodes/solax/internal/buildinfo"
	"github.com/austiecodes/solax/internal/errs"
	"github.com/austiecodes/solax/internal/workflowrpc"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/acprpc"
	"github.com/austiecodes/solax/pkg/protocol"
)

const shutdownTimeout = 2 * time.Second

type childProcess struct {
	cmd      *exec.Cmd
	in       io.WriteCloser
	kill     context.CancelFunc
	peer     *acprpc.Peer
	closed   chan struct{}
	err      error
	session  acp.SessionID
	prompted bool
	finished bool
	result   chan completion
}

type completion struct {
	message acp.MessageID
	value   json.RawMessage
	err     error
}

func startChild(ctx context.Context, rn *run) (*childProcess, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	root, err := filepath.Abs(os.TempDir())
	if err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp(root, "solax-workflow-*")
	if err != nil {
		return nil, err
	}
	life, kill := context.WithCancel(context.WithoutCancel(ctx))
	cmd := exec.CommandContext(life, exe, workflowrpc.Command)
	cmd.Dir = dir
	cmd.Env = []string{"PATH=", "HOME=" + dir, "TMPDIR=" + dir}
	cmd.Stderr = os.Stderr
	defer func() {
		if cmd.Process == nil {
			kill()
			os.RemoveAll(dir)
		}
	}()
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		in.Close()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("%w: start workflow runner: %v", errs.ErrUnavailable, err)
	}

	c := &childProcess{
		cmd: cmd, in: in, kill: kill, peer: acprpc.NewPeer(out, in),
		closed: make(chan struct{}), result: make(chan completion, 1),
	}
	go func() {
		defer close(c.closed)
		if rn == nil {
			c.err = c.peer.Serve(life, nil, nil)
			return
		}
		handle := func(call context.Context, m acprpc.Message) (any, *acprpc.Error) {
			if ctx.Err() != nil {
				return nil, &acprpc.Error{Code: acp.ErrorCodeRequestCancelled, Message: "Workflow stopped"}
			}
			call, cancel := context.WithCancel(call)
			defer cancel()
			stop := context.AfterFunc(ctx, cancel)
			defer stop()
			return rn.reverse(call, m)
		}
		stream := updates{rn: rn, result: c.result}
		c.err = c.peer.Serve(life, handle, func(m acprpc.Message) error { return stream.receive(ctx, m) })
	}()
	return c, nil
}

func (c *childProcess) close() {
	defer os.RemoveAll(c.cmd.Dir)
	defer c.kill()
	ctx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	stop := context.AfterFunc(ctx, c.kill)
	defer stop()
	if c.session != "" {
		if c.prompted && !c.finished {
			_ = c.peer.Notify(acp.AgentMethodsSessionCancel, acp.CancelSessionNotification{SessionID: c.session})
		}
		_ = c.peer.Call(ctx, acp.AgentMethodsSessionClose, acp.CloseSessionRequest{SessionID: c.session}, &acp.CloseSessionResponse{})
	}
	c.in.Close()
	<-c.closed
	if !errors.Is(c.err, io.EOF) {
		c.kill()
	}
	_ = c.cmd.Wait()
}

func (c *childProcess) setup(ctx context.Context, p workflowrpc.Program) (protocol.WorkflowMeta, error) {
	var meta protocol.WorkflowMeta
	req := acp.InitializeRequest{
		ProtocolVersion: acp.CurrentProtocolVersion,
		Info:            acp.Implementation{Name: "solax-server", Version: buildinfo.Effective()},
		Capabilities:    &acp.ClientCapabilities{Elicitation: &acp.ElicitationCapabilities{Form: &acp.ElicitationFormCapabilities{}}},
	}
	if err := req.Capabilities.Meta.Set(workflowrpc.WorkflowKey, workflowrpc.Capabilities{Version: workflowrpc.Version, Methods: workflowrpc.Methods}); err != nil {
		return meta, err
	}
	var init acp.InitializeResponse
	if err := c.peer.Call(ctx, acp.AgentMethodsInitialize, req, &init); err != nil {
		return meta, fmt.Errorf("%w: initialize workflow runner: %w", errs.ErrUnavailable, err)
	}
	if init.ProtocolVersion != acp.CurrentProtocolVersion || init.Capabilities == nil || init.Capabilities.Session == nil {
		return meta, fmt.Errorf("%w: runner does not support ACP v2 sessions", errs.ErrUnavailable)
	}
	caps, ok, err := init.Capabilities.Meta.Get[workflowrpc.Capabilities](workflowrpc.WorkflowKey)
	if err != nil || !ok || caps.Version != workflowrpc.Version {
		return meta, fmt.Errorf("%w: incompatible workflow runner extension", errs.ErrUnavailable)
	}
	newSession := acp.NewSessionRequest{Cwd: acp.AbsolutePath(c.cmd.Dir)}
	if err := newSession.Meta.Set(workflowrpc.WorkflowKey, p); err != nil {
		return meta, err
	}
	var res acp.NewSessionResponse
	if err := c.peer.Call(ctx, acp.AgentMethodsSessionNew, newSession, &res); err != nil {
		return meta, err
	}
	if res.SessionID == "" {
		return meta, errors.New("workflow runner returned an empty session ID")
	}
	c.session = res.SessionID
	meta, ok, err = res.Meta.Get[protocol.WorkflowMeta](workflowrpc.WorkflowKey)
	if err != nil || !ok {
		return meta, errors.New("workflow runner returned invalid script metadata")
	}
	return meta, nil
}

func (c *childProcess) run(ctx context.Context, rn *run, program workflowrpc.Program) (json.RawMessage, error) {
	setup, stop := context.WithTimeout(ctx, setupTimeout)
	_, err := c.setup(setup, program)
	stop()
	if err != nil {
		return nil, err
	}
	return c.execute(ctx, rn)
}

func (c *childProcess) execute(ctx context.Context, rn *run) (json.RawMessage, error) {
	rn.mu.Lock()
	rn.child = c
	rn.mu.Unlock()
	defer func() {
		rn.mu.Lock()
		rn.child = nil
		rn.mu.Unlock()
	}()
	prompt := protocol.Prompt("Run "+rn.w.Title, rand.Text())
	prompt.SessionID = c.session
	c.prompted = true
	var ack acp.PromptResponse
	start, cancel := context.WithTimeout(ctx, setupTimeout)
	err := c.peer.Call(start, acp.AgentMethodsSessionPrompt, prompt, &ack)
	cancel()
	if err != nil {
		return nil, err
	}
	if ack.MessageID == "" {
		return nil, errors.New("missing workflow prompt ID")
	}
	var done completion
	select {
	case done = <-c.result:
	case <-ctx.Done():
		return nil, context.Cause(ctx)
	case <-c.closed:
		select {
		case done = <-c.result:
		default:
			return nil, fmt.Errorf("workflow runner disconnected: %w", c.err)
		}
	}
	if ack.MessageID != done.message {
		return nil, errors.New("workflow prompt ID mismatch")
	}
	c.finished = true
	return done.value, done.err
}

type updates struct {
	rn       *run
	result   chan<- completion
	message  acp.MessageID
	running  bool
	finished bool
}

func (u *updates) receive(ctx context.Context, m acprpc.Message) error {
	if m.Method != acp.ClientMethodsSessionUpdate || ctx.Err() != nil || u.finished {
		return nil
	}
	var n acp.UpdateSessionNotification
	if err := jsonv2.Unmarshal(m.Params, &n); err != nil {
		return err
	}
	session := u.rn.sessionID()
	if session == "" {
		return nil
	}
	if string(n.SessionID) != session {
		return errors.New("workflow update for a different session")
	}
	switch update := n.Update.(type) {
	case acp.SessionUpdateUserMessage:
		if u.message != "" && u.message != update.MessageID {
			return errors.New("unexpected second workflow prompt")
		}
		u.message = update.MessageID
	case acp.SessionUpdateNotice:
		log, ok, err := update.Meta.Get[workflowrpc.Log](workflowrpc.LogKey)
		if err != nil || !ok {
			return err
		}
		if log.Seq <= 0 {
			return errors.New("invalid workflow log sequence")
		}
		return u.rn.r.svc.WorkflowLog(ctx, u.rn.w.Generation, u.rn.id, log.Seq, log.Text)
	case acp.SessionUpdateStateUpdate:
		switch state := update.Value.(type) {
		case acp.StateUpdateRunning:
			u.running = true
		case acp.StateUpdateIdle:
			if !u.running {
				return nil
			}
			done := completion{message: u.message}
			switch end := state.Value.(type) {
			case acp.IdleStateUpdateEndTurn:
				value, ok := end.Meta[workflowrpc.ResultKey]
				if !ok {
					return errors.New("missing workflow result")
				}
				done.value = json.RawMessage(value)
			case acp.IdleStateUpdateCancelled:
				done.err = errors.New("workflow runner cancelled")
			case acp.IdleStateUpdateError:
				done.err = errors.New("workflow runner failed")
				if end.Error != nil && end.Error.Message != "" {
					done.err = errors.New(end.Error.Message)
				}
			default:
				return errors.New("unexpected workflow stop reason")
			}
			u.finished = true
			u.result <- done
		}
	}
	return nil
}
