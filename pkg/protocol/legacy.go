package protocol

import (
	"encoding/json"
	"fmt"
	"time"

	acp "github.com/austiecodes/solax/pkg/acp/v2"
)

// Earlier session_events rows used a type discriminator and one payload field.
func (e *Event) readLegacy(data []byte) error {
	var old struct {
		SessionID string `json:"session_id"`
		TurnID    string `json:"turn_id"`
		Seq       uint64
		At        time.Time
		Type      EventType
		Item      Item
		Session   SessionInfo
		Turn      Turn
		Delta     Delta
		Usage     Usage
		Request   Request
		Notice    Notice
		Raw       json.RawMessage
	}
	if err := json.Unmarshal(data, &old); err != nil {
		return err
	}
	var update acp.SessionUpdate
	switch old.Type {
	case SessionStarted, SessionUpdated, SessionReset, SessionExitedEvent, CommandCompleted:
		update = Lifecycle(old.Type, old.Session)
	case TurnStarted:
		update = Running(old.Turn.Cause)
	case TurnCompleted:
		update = Idle(old.Turn)
	case ItemStarted:
		update = StartItem(old.Item)
	case ItemCompleted:
		update = FinishItem(old.Item)
	case NoticeEmitted:
		update = NoticeUpdate(old.Notice)
	case UsageUpdated:
		update = TokenUsage(old.Usage)
	case RequestOpened, RequestResolved:
		update = RequestState(old.Type, old.Request)
	case ItemDelta:
		d := old.Delta
		switch d.Kind {
		case "text":
			update = MessageChunk(old.TurnID, d.ItemID, d.Text).Update
		case "reasoning":
			update = ThoughtChunk(old.TurnID, d.ItemID, d.Text).Update
		case "tool_output":
			update = ToolOutputChunk(old.TurnID, d.ItemID, d.Text).Update
		default:
			return fmt.Errorf("unknown legacy delta %q", d.Kind)
		}
	default:
		return fmt.Errorf("missing ACP update or unknown legacy event %q", old.Type)
	}
	*e = Event{UpdateSessionNotification: acp.UpdateSessionNotification{SessionID: acp.SessionID(old.SessionID), Update: update}, TurnID: old.TurnID, Seq: old.Seq, At: old.At, Raw: old.Raw}
	return nil
}
