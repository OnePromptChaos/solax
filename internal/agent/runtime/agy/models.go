package agy

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/austiecodes/solax/internal/agent/proc"
	"github.com/austiecodes/solax/pkg/protocol"
)

const modelProbeTimeout = 8 * time.Second

var (
	multiSpace      = regexp.MustCompile(`\s{2,}`)
	agyEffortLevels = []string{"none", "minimal", "low", "medium", "high", "xhigh", "max"}
)

type rawAgyModel struct {
	id   string
	name string
}

type agyModelCatalog struct {
	models         []protocol.ModelInfo
	hyphenFamilies map[string]bool
	colonFamilies  map[string]map[string]string
}

func discoverModelCatalog(ctx context.Context, binary string, env proc.Env) agyModelCatalog {
	ctx, cancel := context.WithTimeout(ctx, modelProbeTimeout)
	defer cancel()
	out, err := env.Stdout(ctx, binary, "models")
	if err != nil {
		return agyModelCatalog{}
	}
	return parseAgyModelCatalog(out)
}

func parseAgyModels(out []byte) []protocol.ModelInfo {
	return parseAgyModelCatalog(out).models
}

func parseAgyModelCatalog(out []byte) agyModelCatalog {
	lines := strings.Split(string(out), "\n")
	raw := make([]rawAgyModel, 0, len(lines))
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
		raw = append(raw, rawAgyModel{id: id, name: name})
	}
	return collapseAgyModels(raw)
}

func parseLevelModelID(id string) (family string, sep byte, level string, ok bool) {
	colon := strings.LastIndexByte(id, ':')
	hyphen := strings.LastIndexByte(id, '-')
	idx := max(colon, hyphen)
	if idx <= 0 || idx >= len(id)-1 {
		return "", 0, "", false
	}
	suffix := id[idx+1:]
	if !slices.Contains(agyEffortLevels, suffix) {
		return "", 0, "", false
	}
	return id[:idx], id[idx], suffix, true
}

func familyLabel(name string, sep byte, level string) string {
	trimmed := strings.TrimSpace(name)
	if strings.HasSuffix(trimmed, ")") {
		if open := strings.LastIndex(trimmed, " ("); open > 0 {
			inner := trimmed[open+2 : len(trimmed)-1]
			if inner != "" && !strings.ContainsAny(inner, "()") {
				return strings.TrimSpace(trimmed[:open])
			}
		}
	}
	if sep == ':' {
		if base, ok := strings.CutSuffix(trimmed, ":"+level); ok && base != "" {
			return base
		}
	}
	return trimmed
}

func orderedAgyEfforts(levels map[string]bool) []string {
	out := make([]string, 0, len(levels))
	for _, lv := range agyEffortLevels {
		if levels[lv] {
			out = append(out, lv)
		}
	}
	return out
}

func collapseAgyModels(raw []rawAgyModel) agyModelCatalog {
	if len(raw) == 0 {
		return agyModelCatalog{}
	}
	rawByID := make(map[string]rawAgyModel, len(raw))
	colonLevels := make(map[string]map[string]bool)
	hyphenLevels := make(map[string]map[string]bool)
	for _, entry := range raw {
		rawByID[entry.id] = entry
		family, sep, level, ok := parseLevelModelID(entry.id)
		if !ok {
			continue
		}
		target := hyphenLevels
		if sep == ':' {
			target = colonLevels
		}
		if target[family] == nil {
			target[family] = make(map[string]bool)
		}
		target[family][level] = true
	}

	colonFamilies := make(map[string]map[string]string)
	for family, levels := range colonLevels {
		if len(levels) > 1 {
			variants := make(map[string]string, len(levels))
			for lv := range levels {
				variants[lv] = family + ":" + lv
			}
			colonFamilies[family] = variants
		}
	}
	hyphenFamilies := make(map[string]bool)
	for family, levels := range hyphenLevels {
		if len(levels) > 1 && colonFamilies[family] == nil {
			if _, hasBase := rawByID[family]; !hasBase {
				hyphenFamilies[family] = true
			}
		}
	}

	models := make([]protocol.ModelInfo, 0, len(raw))
	emitted := make(map[string]bool, len(raw))
	for _, entry := range raw {
		if variants := colonFamilies[entry.id]; variants != nil {
			if emitted[entry.id] {
				continue
			}
			emitted[entry.id] = true
			models = append(models, protocol.ModelInfo{
				ID:      entry.id,
				Name:    entry.name,
				Efforts: orderedAgyEfforts(colonLevels[entry.id]),
			})
			continue
		}
		family, sep, level, ok := parseLevelModelID(entry.id)
		if ok && sep == ':' && colonFamilies[family] != nil {
			if emitted[family] {
				continue
			}
			emitted[family] = true
			name := familyLabel(entry.name, ':', level)
			if base, hasBase := rawByID[family]; hasBase && base.name != "" {
				name = base.name
			}
			models = append(models, protocol.ModelInfo{
				ID:      family,
				Name:    name,
				Efforts: orderedAgyEfforts(colonLevels[family]),
			})
			continue
		}
		if ok && sep == '-' && hyphenFamilies[family] {
			if emitted[family] {
				continue
			}
			emitted[family] = true
			models = append(models, protocol.ModelInfo{
				ID:      family,
				Name:    familyLabel(entry.name, '-', level),
				Efforts: orderedAgyEfforts(hyphenLevels[family]),
			})
			continue
		}
		if emitted[entry.id] {
			continue
		}
		emitted[entry.id] = true
		models = append(models, protocol.ModelInfo{ID: entry.id, Name: entry.name})
	}
	return agyModelCatalog{
		models:         models,
		hyphenFamilies: hyphenFamilies,
		colonFamilies:  colonFamilies,
	}
}

// composeLaunchModel strips a conflicting -<level> suffix when an explicit
// effort overrides it so agy CLI does not ignore the model flag.
func composeLaunchModel(modelID, effort string) string {
	if effort == "" {
		return modelID
	}
	family, sep, level, ok := parseLevelModelID(modelID)
	if ok && sep == '-' && level != effort {
		return family
	}
	return modelID
}

func (c agyModelCatalog) resolveLaunch(modelID, effort string) (launchModel, launchEffort string) {
	modelID = strings.TrimSpace(modelID)
	effort = strings.TrimSpace(effort)
	if modelID != "" && effort != "" {
		if variants := c.colonFamilies[modelID]; variants != nil {
			if concrete, ok := variants[effort]; ok {
				return concrete, ""
			}
		}
	}
	return composeLaunchModel(modelID, effort), effort
}

func (c agyModelCatalog) normalizeReported(raw, configuredModel string) (model, effort string) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", ""
	}
	family, sep, level, ok := parseLevelModelID(raw)
	if !ok {
		return raw, ""
	}
	if sep == ':' && c.colonFamilies[family] != nil && c.colonFamilies[family][level] == raw {
		return family, level
	}
	if sep == '-' && (c.hyphenFamilies[family] || (configuredModel != "" && strings.EqualFold(configuredModel, family))) {
		return family, level
	}
	return raw, ""
}
