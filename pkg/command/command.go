// Package command holds the slash commands that runtimes and Solax offer, and
// the rules to parse, match and suggest them.
package command

// Source tells where a command comes from.
type Source string

const (
	SourceBuiltin   Source = "builtin"
	SourceExtension Source = "extension"
	SourcePrompt    Source = "prompt"
	SourceSkill     Source = "skill"
)

// Scope limits which agents can run a command.
type Scope string

const (
	ScopeAll   Scope = ""
	ScopeSuper Scope = "super"
)

const UnsupportedTerminal = "requires an interactive terminal"

type Command struct {
	Name        string   `json:"name,omitempty"`
	Description string   `json:"description,omitempty"`
	ArgsHint    string   `json:"args_hint,omitempty"`
	Aliases     []string `json:"aliases,omitempty"`
	Source      Source   `json:"source,omitempty"`
	Scope       Scope    `json:"scope,omitempty"`
	Resets      bool     `json:"resets,omitempty"`
	Unsupported string   `json:"unsupported,omitempty"`
}

func (c Command) Supported() bool { return c.Unsupported == "" }

func (c Command) Allowed(scope Scope) bool {
	return c.Scope != ScopeSuper || scope == ScopeSuper
}
