package client

import (
	"context"
	"net/http"

	"github.com/austiecodes/solax/pkg/protocol"
)

func (c *Client) SaveWorkflow(ctx context.Context, source string) (protocol.SavedWorkflow, error) {
	var out protocol.SavedWorkflow
	return out, c.do(ctx, http.MethodPost, "/v1/workflows/saved", nil, protocol.SaveWorkflowRequest{Source: source}, &out)
}

func (c *Client) Workflows(ctx context.Context) (protocol.WorkflowList, error) {
	var out protocol.WorkflowList
	return out, c.do(ctx, http.MethodGet, "/v1/workflows", nil, nil, &out)
}

func (c *Client) Workflow(ctx context.Context, ref string) (protocol.WorkflowItem, error) {
	var out protocol.WorkflowItem
	return out, c.do(ctx, http.MethodGet, "/v1/workflows/"+esc(ref), nil, nil, &out)
}

func (c *Client) ApproveWorkflow(ctx context.Context, id string, r protocol.ApproveWorkflowRequest) (protocol.Workflow, error) {
	var out protocol.Workflow
	return out, c.do(ctx, http.MethodPost, "/v1/workflows/"+esc(id)+"/start", nil, r, &out)
}
