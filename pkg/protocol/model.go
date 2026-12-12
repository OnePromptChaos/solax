package protocol

import (
	acp "github.com/austiecodes/solax/pkg/acp/v2"
)

// ModelOption reports the model of a session as an ACP config_option_update
// with one select option in the model category. Solax knows only the current
// model of a runtime, so the option offers only that value.
func ModelOption(model string) acp.SessionUpdate {
	value := acp.SessionConfigValueID(model)
	options, err := acp.NewSessionConfigSelectOptions([]acp.SessionConfigSelectOption{{Value: value, Name: model}})
	if err != nil {
		panic("protocol: encode model options: " + err.Error())
	}
	category := acp.SessionConfigOptionCategoryModel
	return acp.NewSessionUpdate(acp.SessionUpdateConfigOptionUpdate{ConfigOptions: []acp.SessionConfigOption{
		acp.NewSessionConfigOption(acp.SessionConfigOptionSelect{ConfigID: "model", Name: "Model", Category: &category, CurrentValue: value, Options: options}),
	}})
}

// ModelOf returns the current value of the first select option in the model
// category, and false if u has none.
func ModelOf(u acp.SessionUpdateConfigOptionUpdate) (string, bool) {
	for _, o := range u.ConfigOptions {
		s, ok := o.As[acp.SessionConfigOptionSelect]()
		if ok && s.Category != nil && *s.Category == acp.SessionConfigOptionCategoryModel {
			return string(s.CurrentValue), true
		}
	}
	return "", false
}
