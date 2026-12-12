package protocol

import (
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"fmt"

	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/ir"
)

func (d SessionDeliver) MarshalJSON() ([]byte, error) {
	d.Input.SessionID = acp.SessionID(d.SessionID)
	return json.Marshal(d.Input)
}

func (d *SessionDeliver) UnmarshalJSON(data []byte) error {
	var legacy struct {
		SessionID string    `json:"session_id"`
		Input     *ir.Input `json:"input"`
	}
	if err := json.Unmarshal(data, &legacy); err != nil {
		return err
	}
	var input ir.Input
	if legacy.Input != nil {
		input = *legacy.Input
		input.SessionID = acp.SessionID(legacy.SessionID)
	} else if err := json.Unmarshal(data, &input); err != nil {
		return err
	}
	if input.SessionID == "" {
		return fmt.Errorf("missing sessionId")
	}
	*d = SessionDeliver{SessionID: string(input.SessionID), Input: input}
	return nil
}

type resolution SessionResolve

func (r SessionResolve) MarshalJSON() ([]byte, error) { return jsonv2.Marshal(resolution(r)) }
func (r *SessionResolve) UnmarshalJSON(data []byte) error {
	var decoded resolution
	if err := jsonv2.Unmarshal(data, &decoded); err != nil {
		return err
	}
	if decoded.Decision.Outcome.Variant() == nil {
		var old struct {
			Decision struct {
				Choice string `json:"choice"`
				Reason string `json:"reason"`
			} `json:"decision"`
		}
		if err := json.Unmarshal(data, &old); err != nil {
			return err
		}
		if old.Decision.Choice == "" {
			return fmt.Errorf("missing permission outcome")
		}
		decoded.Decision.Outcome = acp.NewRequestPermissionOutcome(acp.RequestPermissionOutcomeSelected{
			OptionID: acp.PermissionOptionID(old.Decision.Choice),
		})
		if old.Decision.Reason != "" {
			if err := decoded.Decision.Meta.Set("solax.dev/reason", old.Decision.Reason); err != nil {
				return err
			}
		}
	}
	*r = SessionResolve(decoded)
	return nil
}
