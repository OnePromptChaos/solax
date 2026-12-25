package model

import (
	"database/sql/driver"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"fmt"

	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/protocol"
)

type Options map[string]any
type Runtimes []protocol.RuntimeProbe
type SessionRef struct{ *protocol.SessionRef }
type EventPayload struct{ protocol.Event }
type MessagePayload struct{ Update acp.SessionUpdate }
type PromptBlocks []acp.ContentBlock
type Question struct{ *protocol.WorkflowQuestion }
type OptionalID string

func (id OptionalID) Value() (driver.Value, error) {
	if id == "" {
		return nil, nil
	}
	return string(id), nil
}

func (id *OptionalID) Scan(src any) error {
	if src == nil {
		*id = ""
		return nil
	}
	switch v := src.(type) {
	case string:
		*id = OptionalID(v)
		return nil
	case []byte:
		*id = OptionalID(v)
		return nil
	default:
		return fmt.Errorf("expected text or NULL, got %T", src)
	}
}

func (q Question) Value() (driver.Value, error) {
	if q.WorkflowQuestion == nil {
		return "", nil
	}
	return jsonValue(q.WorkflowQuestion)
}

func (q *Question) Scan(src any) error {
	b, err := jsonBytes(src)
	if err != nil {
		return err
	}
	q.WorkflowQuestion = nil
	if len(b) == 0 {
		return nil
	}
	return json.Unmarshal(b, &q.WorkflowQuestion)
}

func jsonValue(v any) (driver.Value, error) {
	b, err := json.Marshal(v)
	return string(b), err
}

func jsonBytes(src any) ([]byte, error) {
	switch v := src.(type) {
	case string:
		return []byte(v), nil
	case []byte:
		return v, nil
	default:
		return nil, fmt.Errorf("expected JSON text, got %T", src)
	}
}

func (o Options) Value() (driver.Value, error) {
	if o == nil {
		return "{}", nil
	}
	return jsonValue(o)
}

func (o *Options) Scan(src any) error {
	b, err := jsonBytes(src)
	if err != nil {
		return err
	}
	*o = nil
	if len(b) == 0 || string(b) == "{}" {
		return nil
	}
	return json.Unmarshal(b, o)
}

func (r Runtimes) Value() (driver.Value, error) {
	if r == nil {
		return "[]", nil
	}
	return jsonValue(r)
}

func (r *Runtimes) Scan(src any) error {
	b, err := jsonBytes(src)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, r)
}

func (r SessionRef) Value() (driver.Value, error) {
	if r.SessionRef == nil {
		return "", nil
	}
	return jsonValue(r.SessionRef)
}

func (r *SessionRef) Scan(src any) error {
	b, err := jsonBytes(src)
	if err != nil {
		return err
	}
	r.SessionRef = nil
	if len(b) == 0 {
		return nil
	}
	return json.Unmarshal(b, &r.SessionRef)
}

func (p MessagePayload) Value() (driver.Value, error) {
	if p.Update == nil {
		return "", nil
	}
	b, err := jsonv2.Marshal(p.Update)
	return string(b), err
}

func (p *MessagePayload) Scan(src any) error {
	b, err := jsonBytes(src)
	if err != nil {
		return err
	}
	p.Update = nil
	if len(b) == 0 {
		return nil
	}
	return jsonv2.Unmarshal(b, &p.Update, jsonv2.WithUnmarshalers(acp.Unmarshalers()))
}

func (p EventPayload) Value() (driver.Value, error) {
	return jsonValue(p.Event)
}

func (p *EventPayload) Scan(src any) error {
	b, err := jsonBytes(src)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, &p.Event)
}

func (p PromptBlocks) Value() (driver.Value, error) {
	if len(p) == 0 {
		return "", nil
	}
	b, err := jsonv2.Marshal(p)
	return string(b), err
}

func (p *PromptBlocks) Scan(src any) error {
	b, err := jsonBytes(src)
	if err != nil {
		return err
	}
	*p = nil
	if len(b) == 0 {
		return nil
	}
	return jsonv2.Unmarshal(b, p, jsonv2.WithUnmarshalers(acp.Unmarshalers()))
}
