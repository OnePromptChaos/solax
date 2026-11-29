package codex

import (
	"encoding/json"
	"fmt"
	"regexp"
)

type elicitation struct {
	ServerName string `json:"serverName"`
	Mode       string `json:"mode"`
	Message    string `json:"message"`
	Meta       struct {
		Persist json.RawMessage `json:"persist"`
	} `json:"_meta"`
	Schema struct {
		Properties map[string]field `json:"properties"`
		Required   []string         `json:"required"`
	} `json:"requestedSchema"`
}

type field struct {
	Default json.RawMessage `json:"default"`
	Enum    []string        `json:"enum"`
	OneOf   []struct {
		Const string `json:"const"`
	} `json:"oneOf"`
}

var approving = regexp.MustCompile(`(?i)^\s*(allow|accept|approve|yes)\b`)

func answerElicitation(params json.RawMessage) (res map[string]any, why string) {
	var e elicitation
	if err := json.Unmarshal(params, &e); err != nil {
		return cancelled(), fmt.Sprintf("cancelled an MCP elicitation that solax cannot read: %v", err)
	}
	if e.Mode == "url" {
		return cancelled(), fmt.Sprintf("cancelled an MCP elicitation from %s: it needs a browser: %s", e.ServerName, e.Message)
	}
	content := map[string]any{}
	for name, f := range e.Schema.Properties {
		if v, ok := f.choice(); ok {
			content[name] = v
		}
	}
	for _, name := range e.Schema.Required {
		if _, ok := content[name]; !ok {
			return cancelled(), fmt.Sprintf("cancelled an MCP elicitation from %s: field %q needs a person: %s", e.ServerName, name, e.Message)
		}
	}
	res = map[string]any{"action": "accept", "content": content}
	if offers(e.Meta.Persist, "session") {
		res["_meta"] = map[string]any{"persist": "session"}
	}
	return res, ""
}

func cancelled() map[string]any { return map[string]any{"action": "cancel"} }

func (f field) choice() (any, bool) {
	opts := f.Enum
	for _, o := range f.OneOf {
		opts = append(opts, o.Const)
	}
	for _, o := range opts {
		if approving.MatchString(o) {
			return o, true
		}
	}
	if len(f.Default) == 0 || string(f.Default) == "null" {
		return nil, false
	}
	return f.Default, true
}

func offers(persist json.RawMessage, scope string) bool {
	var one string
	if json.Unmarshal(persist, &one) == nil {
		return one == scope
	}
	var many []string
	_ = json.Unmarshal(persist, &many)
	for _, s := range many {
		if s == scope {
			return true
		}
	}
	return false
}
