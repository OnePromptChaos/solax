package claude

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
	Value                 string   `json:"value"`
	DisplayName           string   `json:"displayName"`
	Description           string   `json:"description"`
	SupportedEffortLevels []string `json:"supportedEffortLevels"`
}

const modelProbeTimeout = 4 * time.Second

func discoverModels(ctx context.Context, binary string, env proc.Env) []protocol.ModelInfo {
	ctx, cancel := context.WithTimeout(ctx, modelProbeTimeout)
	defer cancel()
	var models []protocol.ModelInfo
	_ = proc.Run(ctx, proc.Config{
		Binary:  binary,
		BaseEnv: env,
		Args: []string{
			"-p", "--input-format", "stream-json", "--output-format", "stream-json",
			"--verbose", "--no-session-persistence", "--setting-sources", "user",
		},
	}, func(p *proc.Proc) {
		w := framing.NewWriter(p.Stdin)
		if err := w.Write(map[string]any{
			"type":       "control_request",
			"request_id": "probe",
			"request":    map[string]any{"subtype": "initialize"},
		}); err != nil {
			return
		}
		_ = p.Stdin.Close()
		r := framing.NewReader(p.Stdout)
		for {
			rec, err := r.Next()
			if err != nil {
				return
			}
			var env struct {
				Type     string `json:"type"`
				Response struct {
					Subtype   string `json:"subtype"`
					RequestID string `json:"request_id"`
					Response  struct {
						Models []probeModel `json:"models"`
					} `json:"response"`
				} `json:"response"`
			}
			if json.Unmarshal(rec, &env) != nil {
				continue
			}
			if env.Type == "control_response" && env.Response.RequestID == "probe" {
				if env.Response.Subtype == "success" {
					models = buildClaudeModels(env.Response.Response.Models)
				}
				return
			}
		}
	})
	return models
}

func buildClaudeModels(raw []probeModel) []protocol.ModelInfo {
	if len(raw) == 0 {
		return nil
	}
	out := make([]protocol.ModelInfo, 0, len(raw))
	seen := make(map[string]bool, len(raw))
	for _, m := range raw {
		id := strings.TrimSpace(m.Value)
		if id == "" || id == "default" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, protocol.ModelInfo{
			ID:          id,
			Name:        strings.TrimSpace(m.DisplayName),
			Description: strings.TrimSpace(m.Description),
			Efforts:     m.SupportedEffortLevels,
		})
	}
	return out
}
