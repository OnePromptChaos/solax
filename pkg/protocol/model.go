package protocol

import (
	"slices"
	"strings"

	acp "github.com/austiecodes/solax/pkg/acp/v2"
)

const (
	ConfigModel  acp.SessionConfigID = "model"
	ConfigEffort acp.SessionConfigID = "effort"
)

func ModelOption(model string) acp.SessionUpdate {
	return acp.SessionUpdateConfigOptionUpdate{ConfigOptions: []acp.SessionConfigOption{
		selectOption(ConfigModel, "Model", acp.SessionConfigOptionCategoryModel, model, nil),
	}}
}

func ConfigOptionUpdate(model, effort string) acp.SessionUpdate {
	return acp.SessionUpdateConfigOptionUpdate{ConfigOptions: ConfigOptions(model, effort)}
}

func selectOption(id acp.SessionConfigID, name string, category acp.SessionConfigOptionCategory, current string, meta acp.Meta) acp.SessionConfigOptionSelect {
	return selectOptionChoices(id, name, category, current, nil, meta)
}

func selectOptionChoices(id acp.SessionConfigID, name string, category acp.SessionConfigOptionCategory, current string, choices []acp.SessionConfigSelectOption, meta acp.Meta) acp.SessionConfigOptionSelect {
	value := acp.SessionConfigValueID(current)
	list := make([]acp.SessionConfigSelectOption, 0, len(choices)+1)
	seen := make(map[acp.SessionConfigValueID]bool, len(choices)+1)
	for _, ch := range choices {
		if seen[ch.Value] {
			continue
		}
		seen[ch.Value] = true
		list = append(list, ch)
	}
	if !seen[value] {
		label := current
		if label == "" {
			label = "Default"
		}
		list = append(list, acp.SessionConfigSelectOption{Value: value, Name: label})
	}
	options, err := acp.NewSessionConfigSelectOptions(list)
	if err != nil {
		panic(err)
	}
	return acp.SessionConfigOptionSelect{
		ConfigID: id, Name: name, Category: &category,
		CurrentValue: value, Options: options, Meta: meta,
	}
}

func ConfigOptions(model, effort string) []acp.SessionConfigOption {
	var opts []acp.SessionConfigOption
	if model != "" {
		opts = append(opts, selectOption(ConfigModel, "Model", acp.SessionConfigOptionCategoryModel, model, nil))
	}
	if effort != "" {
		opts = append(opts, selectOption(ConfigEffort, "Effort", acp.SessionConfigOptionCategoryThoughtLevel, effort, nil))
	}
	return opts
}

func (s SessionStart) ConfigOptions() []acp.SessionConfigOption {
	return ConfigOptions(s.Model, s.Effort)
}

type RuntimeModel struct {
	Runtime        Kind
	Model          string
	Effort         string
	DefaultModel   string
	DefaultEffort  string
	ModelOverride  bool
	EffortOverride bool
}

type SessionConfigState struct {
	Runtime        Kind
	Model          string
	Effort         string
	DefaultModel   string
	DefaultEffort  string
	ModelOverride  bool
	EffortOverride bool
	Models         []ModelInfo
}

func (c SessionConfigState) Options() []acp.SessionConfigOption {
	var modelChoices []acp.SessionConfigSelectOption
	if len(c.Models) > 0 {
		modelChoices = make([]acp.SessionConfigSelectOption, 0, len(c.Models)+1)
		modelChoices = append(modelChoices, acp.SessionConfigSelectOption{Value: "", Name: "Default"})
		for _, m := range c.Models {
			if m.ID == "" {
				continue
			}
			label := m.Name
			if label == "" {
				label = m.ID
			}
			var desc *string
			if m.Description != "" {
				d := m.Description
				desc = &d
			} else if m.Provider != "" {
				d := m.Provider
				desc = &d
			}
			modelChoices = append(modelChoices, acp.SessionConfigSelectOption{
				Value:       acp.SessionConfigValueID(m.ID),
				Name:        label,
				Description: desc,
			})
		}
	}
	var effortChoices []acp.SessionConfigSelectOption
	if c.Runtime != "" {
		levels := ModelEfforts(c.Runtime, c.Models, c.Model)
		effortChoices = make([]acp.SessionConfigSelectOption, 0, len(levels)+1)
		effortChoices = append(effortChoices, acp.SessionConfigSelectOption{Value: "", Name: "Default"})
		for _, lv := range levels {
			effortChoices = append(effortChoices, acp.SessionConfigSelectOption{
				Value: acp.SessionConfigValueID(lv),
				Name:  lv,
			})
		}
	}
	return []acp.SessionConfigOption{
		selectOptionChoices(ConfigModel, "Model", acp.SessionConfigOptionCategoryModel, c.Model, modelChoices, configMeta(c.ModelOverride, c.DefaultModel)),
		selectOptionChoices(ConfigEffort, "Effort", acp.SessionConfigOptionCategoryThoughtLevel, c.Effort, effortChoices, configMeta(c.EffortOverride, c.DefaultEffort)),
	}
}

func DefaultModel(models []ModelInfo) (ModelInfo, bool) {
	for _, m := range models {
		if m.Default && m.ID != "" {
			return m, true
		}
	}
	return ModelInfo{}, false
}

func ResolveModel(models []ModelInfo, id string) (ModelInfo, bool) {
	if strings.TrimSpace(id) == "" {
		return DefaultModel(models)
	}
	return FindModel(models, id)
}

func FindModel(models []ModelInfo, id string) (ModelInfo, bool) {
	id = strings.TrimSpace(id)
	if id == "" || len(models) == 0 {
		return ModelInfo{}, false
	}
	for _, m := range models {
		if m.ID == id {
			return m, true
		}
	}
	for _, m := range models {
		if strings.EqualFold(m.ID, id) {
			return m, true
		}
	}
	for _, m := range models {
		if m.Provider != "" && strings.EqualFold(m.Provider+"/"+m.ID, id) {
			return m, true
		}
		if strings.HasSuffix(strings.ToLower(m.ID), "/"+strings.ToLower(id)) {
			return m, true
		}
	}
	return ModelInfo{}, false
}

var effortRank = map[string]int{
	"off":        0,
	"none":       0,
	"minimal":    1,
	"low":        2,
	"medium":     3,
	"high":       4,
	"xhigh":      5,
	"max":        6,
	"ultra":      7,
	"persistent": 8,
}

func OrderEfforts(levels []string) []string {
	if len(levels) <= 1 {
		return slices.Clone(levels)
	}
	out := make([]string, 0, len(levels))
	seen := make(map[string]bool, len(levels))
	for _, lv := range levels {
		if lv == "" || seen[lv] {
			continue
		}
		seen[lv] = true
		out = append(out, lv)
	}
	slices.SortStableFunc(out, func(a, b string) int {
		ra, oka := effortRank[strings.ToLower(a)]
		rb, okb := effortRank[strings.ToLower(b)]
		switch {
		case oka && okb:
			return ra - rb
		case oka:
			return -1
		case okb:
			return 1
		default:
			return 0
		}
	})
	return out
}

func ModelEfforts(kind Kind, models []ModelInfo, modelID string) []string {
	if m, ok := ResolveModel(models, modelID); ok {
		if m.NoEffort {
			return nil
		}
		if len(m.Efforts) > 0 {
			return OrderEfforts(m.Efforts)
		}
	}
	return kind.EffortLevels()
}

func ModelSupportsEffort(kind Kind, models []ModelInfo, modelID string) bool {
	return len(ModelEfforts(kind, models, modelID)) > 0
}

func ModelDefaultEffort(models []ModelInfo, modelID string) string {
	if m, ok := ResolveModel(models, modelID); ok && !m.NoEffort {
		return strings.TrimSpace(m.DefaultEffort)
	}
	return ""
}

func ReconcileEffort(models []ModelInfo, modelID, effort string) (string, bool) {
	effort = strings.TrimSpace(effort)
	if effort == "" {
		return "", false
	}
	m, ok := ResolveModel(models, modelID)
	if !ok {
		return effort, false
	}
	if m.NoEffort {
		return "", true
	}
	if len(m.Efforts) == 0 {
		return effort, false
	}
	ordered := OrderEfforts(m.Efforts)
	if slices.Contains(ordered, effort) {
		return effort, false
	}
	wantRank, known := effortRank[strings.ToLower(effort)]
	if !known {
		return "", true
	}
	best := ""
	for _, lv := range ordered {
		r, ok := effortRank[strings.ToLower(lv)]
		if ok && r <= wantRank {
			best = lv
		}
	}
	if best == "" && len(ordered) > 0 {
		best = ordered[0]
	}
	return best, best != effort
}

func configMeta(override bool, def string) acp.Meta {
	var m acp.Meta
	_ = m.Set(ACPConfigKey, ACPConfig{Override: override, Default: def})
	return m
}

func MergeConfigOptions(base, overlay []acp.SessionConfigOption) []acp.SessionConfigOption {
	if len(overlay) == 0 {
		return base
	}
	if len(base) == 0 {
		return overlay
	}
	byID := make(map[acp.SessionConfigID]acp.SessionConfigOption, len(overlay))
	for _, o := range overlay {
		if s, ok := o.(acp.SessionConfigOptionSelect); ok {
			byID[s.ConfigID] = o
		}
	}
	out := make([]acp.SessionConfigOption, 0, len(base)+len(overlay))
	seen := make(map[acp.SessionConfigID]bool, len(base))
	for _, o := range base {
		if s, ok := o.(acp.SessionConfigOptionSelect); ok {
			seen[s.ConfigID] = true
			if updated, exists := byID[s.ConfigID]; exists {
				out = append(out, updated)
				continue
			}
		}
		out = append(out, o)
	}
	for _, o := range overlay {
		if s, ok := o.(acp.SessionConfigOptionSelect); ok && !seen[s.ConfigID] {
			out = append(out, o)
		}
	}
	return out
}

func ModelOf(u acp.SessionUpdateConfigOptionUpdate) (string, bool) {
	v, _, _, ok := ConfigOptionOf(u.ConfigOptions, acp.SessionConfigOptionCategoryModel)
	return v, ok
}

func EffortOf(u acp.SessionUpdateConfigOptionUpdate) (string, bool) {
	v, _, _, ok := ConfigOptionOf(u.ConfigOptions, acp.SessionConfigOptionCategoryThoughtLevel)
	return v, ok
}

func ConfigOptionOf(opts []acp.SessionConfigOption, cat acp.SessionConfigOptionCategory) (value string, meta ACPConfig, hasMeta bool, ok bool) {
	for _, o := range opts {
		s, isSel := o.(acp.SessionConfigOptionSelect)
		if isSel && s.Category != nil && *s.Category == cat {
			cfg, found, err := s.Meta.Get[ACPConfig](ACPConfigKey)
			return string(s.CurrentValue), cfg, found && err == nil, true
		}
	}
	return "", ACPConfig{}, false, false
}
