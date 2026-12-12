package protocol

import (
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"fmt"
	"maps"
	"time"

	acp "github.com/austiecodes/solax/pkg/acp/v2"
)

// Event is an ACP session update with the coordinates that Solax adds to
// deliver and replay it. It is encoded as an ACP session/update notification
// that keeps the coordinates in _meta under "solax.dev/event".
type Event struct {
	acp.UpdateSessionNotification
	Seq    uint64
	At     time.Time
	TurnID string
}

func NewEvent(turnID string, update acp.SessionUpdate) Event {
	return Event{TurnID: turnID, UpdateSessionNotification: acp.UpdateSessionNotification{Update: update}}
}

// The _meta keys of Solax start with this prefix.
const metaPrefix = "solax.dev/"

const metaEvent = metaPrefix + "event"

type coordinates struct {
	Seq    uint64    `json:"seq,omitzero"`
	At     time.Time `json:"at,omitzero"`
	TurnID string    `json:"turnId,omitzero"`
}

func (e Event) MarshalJSON() ([]byte, error) {
	if e.Update == nil {
		return nil, fmt.Errorf("protocol: session update is missing")
	}
	n := e.UpdateSessionNotification
	if c := (coordinates{e.Seq, e.At, e.TurnID}); c != (coordinates{}) {
		n.Meta = maps.Clone(n.Meta)
		if n.Meta == nil {
			n.Meta = acp.Meta{}
		}
		n.Meta[metaEvent] = encode(c)
	}
	return jsonv2.Marshal(n, jsonv2.Deterministic(true), jsontext.AllowInvalidUTF8(true))
}

func (e *Event) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	var n acp.UpdateSessionNotification
	if err := jsonv2.UnmarshalDecode(dec, &n, jsonv2.DefaultOptionsV2()); err != nil {
		return err
	}
	if n.Update == nil {
		return fmt.Errorf("protocol: session update is missing")
	}
	c, _, err := n.Meta.Get[coordinates](metaEvent)
	if err != nil {
		return err
	}
	delete(n.Meta, metaEvent)
	if len(n.Meta) == 0 {
		n.Meta = nil
	}
	*e = Event{UpdateSessionNotification: n, Seq: c.Seq, At: c.At, TurnID: c.TurnID}
	return nil
}

// ChannelOf returns the channel that carries u. Chunks of streamed text go
// live and are not stored: the complete message that follows them replaces
// them.
func ChannelOf(u acp.SessionUpdate) Channel {
	switch u.(type) {
	case acp.SessionUpdateAgentMessageChunk, acp.SessionUpdateAgentThoughtChunk, acp.SessionUpdateUserMessageChunk,
		acp.SessionUpdateToolCallContentChunk, acp.SessionUpdateTerminalOutputChunk,
		acp.SessionUpdateCompactionSummaryChunk, acp.SessionUpdateSessionMessageChunk:
		return ChannelLive
	}
	return ChannelReliable
}

// encode encodes a Solax value for _meta or a custom update. The values are
// Solax types with plain fields, so an error is a programming error.
func encode(v any) jsontext.Value {
	raw, err := jsonv2.Marshal(v, jsonv2.Deterministic(true), jsontext.AllowInvalidUTF8(true))
	if err != nil {
		panic(fmt.Sprintf("protocol: encode %T: %v", v, err))
	}
	return raw
}

func meta(key string, v any) acp.Meta { return acp.Meta{key: encode(v)} }

// readMeta returns the value of a Solax _meta key, and whether m holds a
// valid one.
func readMeta[T any](m acp.Meta, key string) (T, bool) {
	v, ok, err := m.Get[T](key)
	return v, ok && err == nil
}
