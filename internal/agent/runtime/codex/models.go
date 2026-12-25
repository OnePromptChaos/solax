package codex

import (
	"cmp"
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/austiecodes/solax/internal/agent/framing"
	"github.com/austiecodes/solax/internal/agent/proc"
	"github.com/austiecodes/solax/pkg/protocol"
)

type modelListItem struct {
	ID                        string `json:"id"`
	Model                     string `json:"model"`
	DisplayName               string `json:"displayName"`
	Description               string `json:"description"`
	Hidden                    bool   `json:"hidden"`
	IsDefault                 bool   `json:"isDefault"`
	SupportedReasoningEfforts []struct {
		ReasoningEffort string `json:"reasoningEffort"`
	} `json:"supportedReasoningEfforts"`
}

type modelListPage struct {
	Data       []modelListItem `json:"data"`
	NextCursor string          `json:"nextCursor"`
}

const modelProbeTimeout = 3 * time.Second

func discoverModels(ctx context.Context, binary string, env proc.Env) []protocol.ModelInfo {
	ctx, cancel := context.WithTimeout(ctx, modelProbeTimeout)
	defer cancel()
	p, err := proc.Start(proc.Config{Binary: binary, Args: []string{"app-server"}, BaseEnv: env})
	if err != nil {
		return nil
	}
	go p.Wait()
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			stopCtx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
			_ = p.Stop(stopCtx, 250*time.Millisecond)
			cancel()
		case <-done:
		}
	}()
	defer func() {
		stopCtx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		_ = p.Stop(stopCtx, 250*time.Millisecond)
		cancel()
	}()

	r := framing.NewReader(p.Stdout)
	w := framing.NewWriter(p.Stdin)
	call := func(id int, method string, params any) (json.RawMessage, bool) {
		req := map[string]any{"jsonrpc": "2.0", "id": id, "method": method}
		if params != nil {
			req["params"] = params
		}
		if err := w.Write(req); err != nil {
			return nil, false
		}
		want := idKey(json.RawMessage(strings.TrimSpace(string(mustMarshal(id)))))
		for {
			rec, err := r.Next()
			if err != nil {
				return nil, false
			}
			var msg rpcMessage
			if json.Unmarshal(rec, &msg) != nil {
				continue
			}
			if len(msg.ID) > 0 && idKey(msg.ID) == want {
				if msg.Error != nil {
					return nil, false
				}
				return msg.Result, true
			}
		}
	}

	if _, ok := call(1, "initialize", map[string]any{
		"clientInfo": map[string]any{"name": "solax", "version": "0.1"},
	}); !ok {
		return nil
	}
	if err := w.Write(map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"}); err != nil {
		return nil
	}

	var raw []modelListItem
	cursor := ""
	for page := range 10 {
		params := map[string]any{}
		if cursor != "" {
			params["cursor"] = cursor
		}
		res, ok := call(2+page, "model/list", params)
		if !ok {
			break
		}
		var body modelListPage
		if json.Unmarshal(res, &body) != nil {
			break
		}
		raw = append(raw, body.Data...)
		if body.NextCursor == "" || body.NextCursor == cursor {
			break
		}
		cursor = body.NextCursor
	}
	return buildCodexModels(raw)
}

func buildCodexModels(raw []modelListItem) []protocol.ModelInfo {
	if len(raw) == 0 {
		return nil
	}
	out := make([]protocol.ModelInfo, 0, len(raw))
	seen := make(map[string]bool, len(raw))
	for _, m := range raw {
		if m.Hidden {
			continue
		}
		id := strings.TrimSpace(cmp.Or(m.Model, m.ID))
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		var efforts []string
		for _, e := range m.SupportedReasoningEfforts {
			if lv := strings.TrimSpace(e.ReasoningEffort); lv != "" {
				efforts = append(efforts, lv)
			}
		}
		out = append(out, protocol.ModelInfo{
			ID:          id,
			Name:        strings.TrimSpace(m.DisplayName),
			Description: strings.TrimSpace(m.Description),
			Efforts:     efforts,
			Default:     m.IsDefault,
		})
	}
	return out
}

func mustMarshal(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}
