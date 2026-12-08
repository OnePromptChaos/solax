package client

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/gorilla/websocket"

	"github.com/austiecodes/solax/pkg/ir"
	"github.com/austiecodes/solax/pkg/protocol"
)

func (c *Client) CreateAgent(ctx context.Context, r protocol.CreateAgentRequest) (protocol.Agent, error) {
	var out protocol.Agent
	return out, c.do(ctx, http.MethodPost, "/v1/agents", nil, r, &out)
}

func (c *Client) UpdateAgent(ctx context.Context, agent string, r protocol.UpdateAgentRequest) (protocol.Agent, error) {
	var out protocol.Agent
	return out, c.do(ctx, http.MethodPatch, "/v1/agents/"+esc(agent), nil, r, &out)
}

func (c *Client) DeleteAgent(ctx context.Context, agent string) error {
	return c.do(ctx, http.MethodDelete, "/v1/agents/"+esc(agent), nil, nil, nil)
}

func (c *Client) Projects(ctx context.Context) ([]protocol.Project, error) {
	var out []protocol.Project
	return out, c.do(ctx, http.MethodGet, "/v1/projects", nil, nil, &out)
}

func (c *Client) CreateProject(ctx context.Context, r protocol.CreateProjectRequest) (protocol.Project, error) {
	var out protocol.Project
	return out, c.do(ctx, http.MethodPost, "/v1/projects", nil, r, &out)
}

func (c *Client) UpdateProject(ctx context.Context, project string, r protocol.UpdateProjectRequest) (protocol.Project, error) {
	var out protocol.Project
	return out, c.do(ctx, http.MethodPatch, "/v1/projects/"+esc(project), nil, r, &out)
}

func (c *Client) DeleteProject(ctx context.Context, project string) error {
	return c.do(ctx, http.MethodDelete, "/v1/projects/"+esc(project), nil, nil, nil)
}

func (c *Client) Dispatch(ctx context.Context, r protocol.DispatchRequest) (protocol.Task, error) {
	var out protocol.Task
	return out, c.do(ctx, http.MethodPost, "/v1/tasks", nil, r, &out)
}

func (c *Client) Tasks(ctx context.Context, limit int) ([]protocol.Task, error) {
	v := url.Values{}
	if limit > 0 {
		v.Set("limit", strconv.Itoa(limit))
	}
	var out []protocol.Task
	return out, c.do(ctx, http.MethodGet, "/v1/tasks", v, nil, &out)
}

func (c *Client) Task(ctx context.Context, id string) (protocol.Task, error) {
	var out protocol.Task
	return out, c.do(ctx, http.MethodGet, "/v1/tasks/"+esc(id), nil, nil, &out)
}

func (c *Client) FollowUp(ctx context.Context, id, text string) (protocol.Task, error) {
	return c.sendTask(ctx, id, protocol.FollowUpRequest{Text: text, Mode: "follow_up"})
}

func (c *Client) Steer(ctx context.Context, id, text string) (protocol.Task, error) {
	return c.sendTask(ctx, id, protocol.FollowUpRequest{Text: text, Mode: "steer"})
}

func (c *Client) sendTask(ctx context.Context, id string, r protocol.FollowUpRequest) (protocol.Task, error) {
	var out protocol.Task
	return out, c.do(ctx, http.MethodPost, "/v1/tasks/"+esc(id)+"/messages", nil, r, &out)
}

func (c *Client) CancelTask(ctx context.Context, id string) (protocol.Task, error) {
	var out protocol.Task
	return out, c.do(ctx, http.MethodPost, "/v1/tasks/"+esc(id)+"/cancel", nil, nil, &out)
}

func (c *Client) InterruptTask(ctx context.Context, id string) (protocol.Task, error) {
	var out protocol.Task
	return out, c.do(ctx, http.MethodPost, "/v1/tasks/"+esc(id)+"/interrupt", nil, nil, &out)
}

func (c *Client) SessionEvents(ctx context.Context, session string, after int64) ([]ir.Event, error) {
	v := url.Values{}
	if after > 0 {
		v.Set("after", strconv.FormatInt(after, 10))
	}
	var out []ir.Event
	return out, c.do(ctx, http.MethodGet, "/v1/sessions/"+esc(session)+"/events", v, nil, &out)
}

func (c *Client) SessionInputs(ctx context.Context, session string) ([]protocol.PendingInput, error) {
	var out []protocol.PendingInput
	return out, c.do(ctx, http.MethodGet, "/v1/sessions/"+esc(session)+"/inputs", nil, nil, &out)
}

func (c *Client) CancelSessionInput(ctx context.Context, session, input string) error {
	return c.do(ctx, http.MethodDelete, "/v1/sessions/"+esc(session)+"/inputs/"+esc(input), nil, nil, nil)
}

func (c *Client) SteerSessionInput(ctx context.Context, session, input string) error {
	return c.do(ctx, http.MethodPost, "/v1/sessions/"+esc(session)+"/inputs/"+esc(input)+"/steer", nil, nil, nil)
}

func (c *Client) Stream(ctx context.Context, fn func(protocol.Push)) error {
	return c.StreamReady(ctx, nil, fn)
}

func (c *Client) StreamReady(ctx context.Context, ready func(), fn func(protocol.Push)) error {
	u := strings.TrimRight(c.BaseURL, "/") + "/v1/stream"
	u = "ws" + strings.TrimPrefix(u, "http")
	ws, _, err := websocket.DefaultDialer.DialContext(ctx, u, http.Header{"Authorization": {"Bearer " + c.Token}})
	if err != nil {
		return err
	}
	defer ws.Close()
	ws.SetReadLimit(16 << 20)
	stop := context.AfterFunc(ctx, func() { ws.Close() })
	defer stop()
	if ready != nil {
		ready()
	}
	for {
		_ = ws.SetReadDeadline(time.Now().Add(90 * time.Second))
		_, b, err := ws.ReadMessage()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		var p protocol.Push
		if json.Unmarshal(b, &p) == nil {
			fn(p)
		}
	}
}
