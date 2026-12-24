package agy

import (
	"context"
	"regexp"
	"strings"
	"time"

	"github.com/austiecodes/solax/internal/agent/proc"
	"github.com/austiecodes/solax/pkg/protocol"
)

const modelProbeTimeout = 8 * time.Second

var multiSpace = regexp.MustCompile(`\s{2,}`)

func discoverModels(ctx context.Context, binary string, env proc.Env) []protocol.ModelInfo {
	ctx, cancel := context.WithTimeout(ctx, modelProbeTimeout)
	defer cancel()
	out, err := env.Stdout(ctx, binary, "models")
	if err != nil {
		return nil
	}
	return parseAgyModels(out)
}

func parseAgyModels(out []byte) []protocol.ModelInfo {
	lines := strings.Split(string(out), "\n")
	models := make([]protocol.ModelInfo, 0, len(lines))
	seen := make(map[string]bool, len(lines))
	for _, line := range lines {
		line = strings.TrimSpace(strings.ReplaceAll(line, "\r", ""))
		if line == "" || strings.HasPrefix(strings.ToLower(line), "fetching ") {
			continue
		}
		var id, name string
		if left, right, ok := strings.Cut(line, "\t"); ok {
			id, name = strings.TrimSpace(left), strings.TrimSpace(right)
		} else if loc := multiSpace.FindStringIndex(line); loc != nil {
			id, name = strings.TrimSpace(line[:loc[0]]), strings.TrimSpace(line[loc[1]:])
		} else {
			continue
		}
		if id == "" || strings.ContainsAny(id, " \t") || seen[id] {
			continue
		}
		seen[id] = true
		models = append(models, protocol.ModelInfo{ID: id, Name: name})
	}
	return models
}
