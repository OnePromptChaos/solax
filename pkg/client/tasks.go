package client

import (
	"context"
	"net/http"
	"net/url"
	"strconv"

	"github.com/austiecodes/solax/pkg/protocol"
)

func (c *Client) CreateBot(ctx context.Context, r protocol.CreateBotRequest) (protocol.Bot, error) {
	var out protocol.Bot
	return out, c.do(ctx, http.MethodPost, "/v1/bots", nil, r, &out)
}

func (c *Client) UpdateBot(ctx context.Context, bot string, r protocol.UpdateBotRequest) (protocol.Bot, error) {
	var out protocol.Bot
	return out, c.do(ctx, http.MethodPatch, "/v1/bots/"+esc(bot), nil, r, &out)
}

func (c *Client) DeleteBot(ctx context.Context, bot string) error {
	return c.do(ctx, http.MethodDelete, "/v1/bots/"+esc(bot), nil, nil, nil)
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
