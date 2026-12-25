package pi

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/austiecodes/solax/internal/agent/framing"
	"github.com/austiecodes/solax/internal/agent/proc"
	"github.com/austiecodes/solax/pkg/protocol"
)

type probeModel struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Provider  string `json:"provider"`
	Reasoning bool   `json:"reasoning"`
}

const modelProbeTimeout = 3 * time.Second

func discoverModels(ctx context.Context, binary string, env proc.Env) []protocol.ModelInfo {
	ctx, cancel := context.WithTimeout(ctx, modelProbeTimeout)
	defer cancel()
	var models []protocol.ModelInfo
	_ = proc.Run(ctx, proc.Config{Binary: binary, Args: []string{"--mode", "rpc", "--no-session"}, BaseEnv: env}, func(p *proc.Proc) {
		w := framing.NewWriter(p.Stdin)
		if err := w.Write(map[string]any{"id": "probe", "type": "get_available_models"}); err != nil {
			return
		}
		_ = p.Stdin.Close()
		r := framing.NewReader(p.Stdout)
		for {
			rec, err := r.Next()
			if err != nil {
				return
			}
			var res struct {
				ID      string `json:"id"`
				Type    string `json:"type"`
				Success bool   `json:"success"`
				Data    struct {
					Models []probeModel `json:"models"`
				} `json:"data"`
			}
			if json.Unmarshal(rec, &res) != nil {
				continue
			}
			if res.Type == "response" && res.ID == "probe" {
				if res.Success {
					models = buildPiModels(res.Data.Models)
				}
				return
			}
		}
	})
	return models
}

func buildPiModels(raw []probeModel) []protocol.ModelInfo {
	if len(raw) == 0 {
		return nil
	}
	counts := make(map[string]int, len(raw))
	for _, m := range raw {
		if id := strings.TrimSpace(m.ID); id != "" {
			counts[id]++
		}
	}
	out := make([]protocol.ModelInfo, 0, len(raw))
	seen := make(map[string]bool, len(raw))
	for _, m := range raw {
		id := strings.TrimSpace(m.ID)
		if id == "" {
			continue
		}
		provider := strings.TrimSpace(m.Provider)
		if counts[id] > 1 && provider != "" {
			id = provider + "/" + id
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		info := protocol.ModelInfo{
			ID:       id,
			Name:     strings.TrimSpace(m.Name),
			Provider: provider,
		}
		if !m.Reasoning {
			info.Efforts = []string{"off"}
		}
		out = append(out, info)
	}
	return out
}
