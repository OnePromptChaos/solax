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

// ModelOption reports the model of a session as an ACP config_option_update
// with one select option in the model category.
func ModelOption(model string) acp.SessionUpdate {
	return acp.SessionUpdateConfigOptionUpdate{ConfigOptions: []acp.SessionConfigOption{
		selectOption(ConfigModel, "Model", acp.SessionConfigOptionCategoryModel, model, nil),
	}}
}

// ConfigOptionUpdate reports the non-empty model and effort of a runtime
// session as an ACP config_option_update.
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

func ModelEfforts(kind Kind, models []ModelInfo, modelID string) []string {
	if m, ok := FindModel(models, modelID); ok && len(m.Efforts) > 0 {
		return slices.Clone(m.Efforts)
	}
	return kind.EffortLevels()
}

func configMeta(override bool, def string) acp.Meta {
	var m acp.Meta
	_ = m.Set(ACPConfigKey, ACPConfig{Override: override, Default: def})
	return m
}

// MergeConfigOptions overlays updated options onto base by ConfigID, keeping
// the order of base and appending new options from overlay.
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

// ModelOf returns the current value of the first select option in the model
// category, and false if u has none.
func ModelOf(u acp.SessionUpdateConfigOptionUpdate) (string, bool) {
	v, _, _, ok := ConfigOptionOf(u.ConfigOptions, acp.SessionConfigOptionCategoryModel)
	return v, ok
}

// EffortOf returns the current value of the first select option in the
// thought_level category, and false if u has none.
func EffortOf(u acp.SessionUpdateConfigOptionUpdate) (string, bool) {
	v, _, _, ok := ConfigOptionOf(u.ConfigOptions, acp.SessionConfigOptionCategoryThoughtLevel)
	return v, ok
}

// ConfigOptionOf returns the current value and optional Solax config metadata
// of the first select option in category cat.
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
