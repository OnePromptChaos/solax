package client

import (
	"cmp"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/coder/websocket"

	"github.com/austiecodes/solax/internal/acprpc"
	"github.com/austiecodes/solax/internal/buildinfo"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/protocol"
)

const (
	acpPingEvery   = 20 * time.Second
	acpPingTimeout = 10 * time.Second
)

type ACPHandlers struct {
	Name    string
	Watch   bool
	Version string
	Update  func(protocol.Event)
	Push    func(protocol.Push)
	Form    func(context.Context, acp.CreateElicitationRequestFormSession) (acp.CreateElicitationResponse, error)
	Answer  func(protocol.ACPAnswerResult)
}

type ACP struct {
	Agent acp.InitializeResponse
	peer  *acprpc.Peer
	stop  context.CancelFunc
	done  chan struct{}
	err   error
}

func (c *Client) wsHTTPClient() *http.Client {
	// Never inherit a non-zero http.Client.Timeout onto a long-lived WebSocket connection.
	if c.HTTP != nil && c.HTTP.Transport != nil {
		return &http.Client{Transport: c.HTTP.Transport}
	}
	return &http.Client{Transport: http.DefaultTransport}
}

func (c *Client) dial(ctx context.Context, path string) (*websocket.Conn, error) {
	u := strings.TrimRight(c.BaseURL, "/") + path
	u = "ws" + strings.TrimPrefix(u, "http")
	dialCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	ws, res, err := websocket.Dial(dialCtx, u, &websocket.DialOptions{
		HTTPClient:      c.wsHTTPClient(),
		HTTPHeader:      http.Header{"Authorization": {"Bearer " + c.Token}},
		CompressionMode: websocket.CompressionContextTakeover,
	})
	if err != nil && res != nil {
		return nil, &Error{Status: res.StatusCode, Message: http.StatusText(res.StatusCode)}
	}
	return ws, err
}

func (c *Client) DialACP(ctx context.Context, h ACPHandlers) (*ACP, error) {
	caps := &acp.ClientCapabilities{Session: &acp.ClientSessionCapabilities{Commands: &acp.CommandsCapabilities{}}}
	if h.Form != nil {
		caps.Elicitation = &acp.ElicitationCapabilities{Form: &acp.ElicitationFormCapabilities{}}
	}
	if err := caps.Meta.Set(protocol.ACPDesktopKey, protocol.ACPDesktop{Version: protocol.ACPDesktopVersion, Watch: h.Watch}); err != nil {
		return nil, err
	}
	ws, err := c.dial(ctx, protocol.ACPPath)
	if err != nil {
		return nil, err
	}
	life, stop := context.WithCancel(ctx)
	a := &ACP{peer: acprpc.NewWebSocket(ws), stop: stop, done: make(chan struct{})}
	go func() {
		defer close(a.done)
		defer stop()
		defer ws.CloseNow()
		pingDone := make(chan struct{})
		go func() {
			defer close(pingDone)
			t := time.NewTicker(acpPingEvery)
			defer t.Stop()
			for {
				select {
				case <-life.Done():
					return
				case <-t.C:
					pingCtx, cancel := context.WithTimeout(life, acpPingTimeout)
					err := ws.Ping(pingCtx)
					cancel()
					if err != nil {
						stop()
						return
					}
				}
			}
		}()
		a.err = a.peer.Serve(life, h.request, h.notify)
		stop()
		<-pingDone
	}()
	setup, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req := acp.InitializeRequest{
		ProtocolVersion: acp.CurrentProtocolVersion,
		Info:            acp.Implementation{Name: cmp.Or(h.Name, "solax-desktop"), Version: cmp.Or(h.Version, buildinfo.Effective())},
		Capabilities:    caps,
	}
	if err := a.peer.Call(setup, acp.AgentMethodsInitialize, req, &a.Agent); err != nil {
		stop()
		return nil, err
	}
	if a.Agent.ProtocolVersion != acp.CurrentProtocolVersion {
		stop()
		return nil, fmt.Errorf("unsupported ACP version %d", a.Agent.ProtocolVersion)
	}
	if caps := a.Agent.Capabilities; caps != nil {
		ext, ok, err := caps.Meta.Get[protocol.ACPDesktop](protocol.ACPDesktopKey)
		if err != nil || ok && ext.Version != protocol.ACPDesktopVersion || h.Watch && (!ok || !ext.Watch) {
			stop()
			return nil, errors.New("incompatible Solax ACP extension")
		}
	}
	return a, nil
}

func (a *ACP) Done() <-chan struct{} { return a.done }

func (a *ACP) Wait() error {
	<-a.done
	return a.err
}

func (a *ACP) Close() error {
	a.stop()
	err := a.Wait()
	if errors.Is(err, context.Canceled) {
		return nil
	}
	return err
}

func (h ACPHandlers) request(ctx context.Context, m acprpc.Message) (any, *acprpc.Error) {
	if m.Method != acp.ClientMethodsElicitationCreate || h.Form == nil {
		return nil, &acprpc.Error{Code: acp.ErrorCodeMethodNotFound, Message: "Unsupported client method"}
	}
	var form acp.CreateElicitationRequestFormSession
	if err := json.Unmarshal(m.Params, &form, json.WithUnmarshalers(acp.Unmarshalers())); err != nil || form.Mode != "form" || form.SessionID == "" {
		return nil, &acprpc.Error{Code: acp.ErrorCodeInvalidParams, Message: "Expected a session form"}
	}
	answer, err := h.Form(ctx, form)
	if err != nil {
		return nil, &acprpc.Error{Code: acp.ErrorCodeInvalidParams, Message: err.Error()}
	}
	return answer, nil
}

func (h ACPHandlers) notify(m acprpc.Message) error {
	switch m.Method {
	case acp.ClientMethodsSessionUpdate:
		var event protocol.Event
		if err := json.Unmarshal(m.Params, &event); err != nil {
			return err
		}
		if h.Update != nil {
			h.Update(event)
		}
	case protocol.ACPPushMethod:
		var p protocol.Push
		if err := json.Unmarshal(m.Params, &p); err != nil {
			return err
		}
		if h.Push != nil {
			h.Push(p)
		}
	case protocol.ACPAnswerMethod:
		var answer protocol.ACPAnswerResult
		if err := json.Unmarshal(m.Params, &answer); err != nil {
			return err
		}
		if h.Answer != nil {
			h.Answer(answer)
		}
	}
	return nil
}

func (a *ACP) List(ctx context.Context, req acp.ListSessionsRequest) (acp.ListSessionsResponse, error) {
	var out acp.ListSessionsResponse
	err := a.peer.Call(ctx, acp.AgentMethodsSessionList, req, &out)
	return out, err
}

func (a *ACP) New(ctx context.Context, req acp.NewSessionRequest) (acp.NewSessionResponse, error) {
	var out acp.NewSessionResponse
	err := a.peer.Call(ctx, acp.AgentMethodsSessionNew, req, &out)
	return out, err
}

func (a *ACP) Resume(ctx context.Context, req acp.ResumeSessionRequest) (acp.ResumeSessionResponse, error) {
	var out acp.ResumeSessionResponse
	err := a.peer.Call(ctx, acp.AgentMethodsSessionResume, req, &out)
	return out, err
}

func (a *ACP) Prompt(ctx context.Context, req acp.PromptRequest) (acp.PromptResponse, error) {
	var out acp.PromptResponse
	err := a.peer.Call(ctx, acp.AgentMethodsSessionPrompt, req, &out)
	return out, err
}

func (a *ACP) SetTitle(ctx context.Context, id acp.SessionID, title string) (acp.SetSessionTitleResponse, error) {
	var out acp.SetSessionTitleResponse
	err := a.peer.Call(ctx, acp.AgentMethodsSessionSetTitle, acp.SetSessionTitleRequest{SessionID: id, Title: title}, &out)
	return out, err
}

func (a *ACP) Cancel(id acp.SessionID) error {
	return a.peer.Notify(acp.AgentMethodsSessionCancel, acp.CancelSessionNotification{SessionID: id})
}

func (a *ACP) CloseSession(ctx context.Context, id acp.SessionID) error {
	return a.peer.Call(ctx, acp.AgentMethodsSessionClose, acp.CloseSessionRequest{SessionID: id}, nil)
}

func (a *ACP) Status(ctx context.Context, id acp.SessionID) (acp.SessionStatusResponse, error) {
	var out acp.SessionStatusResponse
	err := a.peer.Call(ctx, acp.AgentMethodsSessionStatus, acp.SessionStatusRequest{SessionID: id}, &out)
	return out, err
}

func (a *ACP) Options(ctx context.Context, req acp.SessionOptionsRequest) (acp.SessionOptionsResponse, error) {
	var out acp.SessionOptionsResponse
	err := a.peer.Call(ctx, acp.AgentMethodsSessionOptions, req, &out)
	return out, err
}

func (a *ACP) SetConfigOption(ctx context.Context, req acp.SetSessionConfigOptionRequest) (acp.SetSessionConfigOptionResponse, error) {
	var out acp.SetSessionConfigOptionResponse
	err := a.peer.Call(ctx, acp.AgentMethodsSessionSetConfigOption, req, &out)
	return out, err
}
