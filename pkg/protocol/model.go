package protocol

import acp "github.com/austiecodes/solax/pkg/acp/v2"

// ModelOption reports the model of a session as an ACP config_option_update
// with one select option in the model category. Solax knows only the current
// model of a runtime, so the option offers only that value.
func ModelOption(model string) acp.SessionUpdate {
	return acp.SessionUpdateConfigOptionUpdate{ConfigOptions: []acp.SessionConfigOption{
		selectOption("model", "Model", acp.SessionConfigOptionCategoryModel, model),
	}}
}

func selectOption(id acp.SessionConfigID, name string, category acp.SessionConfigOptionCategory, current string) acp.SessionConfigOptionSelect {
	value := acp.SessionConfigValueID(current)
	options, err := acp.NewSessionConfigSelectOptions([]acp.SessionConfigSelectOption{{Value: value, Name: current}})
	if err != nil {
		panic(err)
	}
	return acp.SessionConfigOptionSelect{ConfigID: id, Name: name, Category: &category, CurrentValue: value, Options: options}
}

func ConfigOptions(model, effort string) []acp.SessionConfigOption {
	var opts []acp.SessionConfigOption
	if model != "" {
		opts = append(opts, selectOption("model", "Model", acp.SessionConfigOptionCategoryModel, model))
	}
	if effort != "" {
		opts = append(opts, selectOption("effort", "Effort", acp.SessionConfigOptionCategoryThoughtLevel, effort))
	}
	return opts
}

func (s SessionStart) ConfigOptions() []acp.SessionConfigOption {
	return ConfigOptions(s.Model, s.Effort)
}

// ModelOf returns the current value of the first select option in the model
// category, and false if u has none.
func ModelOf(u acp.SessionUpdateConfigOptionUpdate) (string, bool) {
	for _, o := range u.ConfigOptions {
		s, ok := o.(acp.SessionConfigOptionSelect)
		if ok && s.Category != nil && *s.Category == acp.SessionConfigOptionCategoryModel {
			return string(s.CurrentValue), true
		}
	}
	return "", false
}
