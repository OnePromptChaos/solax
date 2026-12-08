package client

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/austiecodes/solax/pkg/protocol"
)

type Error struct {
	Status  int
	Message string
}

func (e *Error) Error() string { return fmt.Sprintf("server: %d %s", e.Status, e.Message) }

type Client struct {
	BaseURL string
	Token   string
	HTTP    *http.Client
}

func New(baseURL, token string) *Client {
	return &Client{BaseURL: baseURL, Token: token, HTTP: &http.Client{Timeout: 30 * time.Second}}
}

func (c *Client) do(ctx context.Context, method, path string, query url.Values, in, out any) error {
	u := strings.TrimRight(c.BaseURL, "/") + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, body)
	if err != nil {
		return err
	}
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json")
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	hc := c.HTTP
	if hc == nil {
		hc = http.DefaultClient
	}
	res, err := hc.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, 32<<20))
	if err != nil {
		return err
	}
	if res.StatusCode >= 300 {
		var e protocol.ErrorResponse
		if json.Unmarshal(data, &e) != nil || e.Error == "" {
			e.Error = strings.TrimSpace(string(data))
		}
		return &Error{Status: res.StatusCode, Message: e.Error}
	}
	if out == nil || len(data) == 0 {
		return nil
	}
	return json.Unmarshal(data, out)
}

func esc(s string) string { return url.PathEscape(s) }

func (c *Client) Machines(ctx context.Context) ([]protocol.Machine, error) {
	var out []protocol.Machine
	return out, c.do(ctx, http.MethodGet, "/v1/machines", nil, nil, &out)
}

func (c *Client) EnrollMachine(ctx context.Context, r protocol.MachineEnrollment) (protocol.MachineEnrolled, error) {
	var out protocol.MachineEnrolled
	return out, c.do(ctx, http.MethodPost, "/v1/machines/enroll", nil, r, &out)
}

func (c *Client) RegisterMachine(ctx context.Context, r protocol.MachineEnrollment) (protocol.MachineEnrolled, error) {
	var out protocol.MachineEnrolled
	return out, c.do(ctx, http.MethodPost, "/v1/machines", nil, r, &out)
}

func (c *Client) ApproveMachine(ctx context.Context, code string) (protocol.Machine, error) {
	var out protocol.Machine
	return out, c.do(ctx, http.MethodPost, "/v1/machines/approve", nil, protocol.ApproveMachineRequest{Code: code}, &out)
}

func (c *Client) RevokeMachine(ctx context.Context, machineID string) error {
	return c.do(ctx, http.MethodDelete, "/v1/machines/"+esc(machineID), nil, nil, nil)
}

func (c *Client) Agents(ctx context.Context) ([]protocol.Agent, error) {
	var out []protocol.Agent
	return out, c.do(ctx, http.MethodGet, "/v1/agents", nil, nil, &out)
}

func (c *Client) SuperMessages(ctx context.Context, since int64) ([]protocol.Message, error) {
	v := url.Values{}
	if since > 0 {
		v.Set("since", strconv.FormatInt(since, 10))
	}
	var out []protocol.Message
	return out, c.do(ctx, http.MethodGet, "/v1/super/messages", v, nil, &out)
}

func (c *Client) SendToSuper(ctx context.Context, text string) (protocol.Message, error) {
	var out protocol.Message
	return out, c.do(ctx, http.MethodPost, "/v1/super/messages", nil, protocol.TextRequest{Text: text}, &out)
}

func (c *Client) SteerSuper(ctx context.Context, text string) (protocol.Message, error) {
	var out protocol.Message
	return out, c.do(ctx, http.MethodPost, "/v1/super/messages", nil, protocol.TextRequest{Text: text, Mode: "steer"}, &out)
}

func (c *Client) InterruptSuper(ctx context.Context) error {
	return c.do(ctx, http.MethodPost, "/v1/super/interrupt", nil, nil, nil)
}

func (c *Client) Ping(ctx context.Context) error {
	if err := c.do(ctx, http.MethodGet, "/healthz", nil, nil, nil); err != nil {
		return err
	}
	if c.Token == "" {
		return nil
	}
	return c.do(ctx, http.MethodGet, "/v1/agents", nil, nil, nil)
}

func (c *Client) Recall(ctx context.Context, id string) (protocol.Object, error) {
	var out protocol.Object
	return out, c.do(ctx, http.MethodGet, "/v1/objects/"+esc(id), nil, nil, &out)
}
