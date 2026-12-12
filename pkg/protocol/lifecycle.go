package protocol

import (
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"strings"

	acp "github.com/austiecodes/solax/pkg/acp/v2"
)

// Lifecycle reports a change that ACP has no session update for: the agent
// session started, changed, reset or exited, or a slash command completed
// without a turn. It is encoded as a custom session update; ACP reserves
// tags that start with "_" for such updates.
type Lifecycle struct {
	Kind     LifecycleKind `json:"-"`
	Ref      *SessionRef   `json:"ref,omitzero"`
	Model    string        `json:"model,omitzero"`
	Caps     *Caps         `json:"caps,omitzero"`
	ExitCode *int          `json:"exitCode,omitzero"`
	Reason   string        `json:"reason,omitzero"`
}

// LifecycleKind is the tag of a Lifecycle update.
type LifecycleKind string

const (
	LifecycleStarted     LifecycleKind = "_solax/session_started"
	LifecycleUpdated     LifecycleKind = "_solax/session_updated"
	LifecycleReset       LifecycleKind = "_solax/session_reset"
	LifecycleExited      LifecycleKind = "_solax/session_exited"
	LifecycleCommandDone LifecycleKind = "_solax/command_completed"
)

const lifecyclePrefix = "_solax/"

func (l Lifecycle) Update() acp.SessionUpdate {
	var members map[string]jsontext.Value
	if err := jsonv2.Unmarshal(encode(l), &members); err != nil {
		panic("protocol: decode lifecycle members: " + err.Error())
	}
	if len(members) == 0 {
		members = nil
	}
	return acp.NewSessionUpdate(acp.SessionUpdateCustom{SessionUpdate: string(l.Kind), AdditionalProperties: members})
}

// LifecycleOf returns the Lifecycle in u, and false if u is not one.
func LifecycleOf(u acp.SessionUpdate) (Lifecycle, bool) {
	c, ok := u.As[acp.SessionUpdateCustom]()
	if !ok || !strings.HasPrefix(c.SessionUpdate, lifecyclePrefix) {
		return Lifecycle{}, false
	}
	var l Lifecycle
	if raw, err := jsonv2.Marshal(c.AdditionalProperties); err != nil || jsonv2.Unmarshal(raw, &l) != nil {
		return Lifecycle{}, false
	}
	l.Kind = LifecycleKind(c.SessionUpdate)
	return l, true
}
