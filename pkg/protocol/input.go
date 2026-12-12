package protocol

import (
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"fmt"
	"maps"

	acp "github.com/austiecodes/solax/pkg/acp/v2"
)

// Input is a prompt that the server delivers to an agent session in a
// session.deliver message. It is encoded as an ACP session/prompt request, or
// as a session/cancel notification for ModeInterrupt. Mode and Reminders are
// in _meta under "solax.dev/routing".
type Input struct {
	acp.PromptRequest
	Mode      InputMode
	Reminders []string
}

const metaRouting = metaPrefix + "routing"

type routing struct {
	Mode      InputMode `json:"mode"`
	Reminders []string  `json:"reminders,omitzero"`
}

// Prompt returns a prompt request with text and images. ref becomes the
// idempotency key, so that a session can drop an input that it already took.
func Prompt(text, ref string, images ...acp.ContentBlockImage) acp.PromptRequest {
	var req acp.PromptRequest
	if text != "" || len(images) == 0 {
		req.Prompt = append(req.Prompt, acp.ContentBlockText{Text: text})
	}
	for _, img := range images {
		req.Prompt = append(req.Prompt, img)
	}
	if ref != "" {
		req.IdempotencyKey = new(acp.IdempotencyKey(ref))
	}
	return req
}

func (in Input) Text() string { return Text(in.Prompt) }

func (in Input) Images() []acp.ContentBlockImage {
	var images []acp.ContentBlockImage
	for _, block := range in.Prompt {
		if img, ok := block.(acp.ContentBlockImage); ok {
			images = append(images, img)
		}
	}
	return images
}

// Ref returns the reference of the input batch that the server delivered. It
// travels as the idempotency key of the prompt.
func (in Input) Ref() string {
	if in.IdempotencyKey == nil {
		return ""
	}
	return string(*in.IdempotencyKey)
}

func (in *Input) SetRef(ref string) {
	in.IdempotencyKey = nil
	if ref != "" {
		in.IdempotencyKey = new(acp.IdempotencyKey(ref))
	}
}

func (in Input) MarshalJSON() ([]byte, error) {
	m := maps.Clone(in.Meta)
	if m == nil {
		m = acp.Meta{}
	}
	m[metaRouting] = encode(routing{in.Mode, in.Reminders})
	if in.Mode == ModeInterrupt {
		return jsonv2.Marshal(acp.CancelSessionNotification{SessionID: in.SessionID, Meta: m})
	}
	req := in.PromptRequest
	req.Meta = m
	if len(req.Prompt) == 0 {
		req.Prompt = []acp.ContentBlock{acp.ContentBlockText{Text: ""}}
	}
	return jsonv2.Marshal(req)
}

func (in *Input) UnmarshalJSONFrom(dec *jsontext.Decoder) error {
	var req acp.PromptRequest
	if err := jsonv2.UnmarshalDecode(dec, &req, jsonv2.DefaultOptionsV2()); err != nil {
		return err
	}
	r, _ := readMeta[routing](req.Meta, metaRouting)
	if r.Mode == "" {
		r.Mode = ModePrompt
	}
	if r.Mode != ModeInterrupt && len(req.Prompt) == 0 {
		return fmt.Errorf("protocol: empty prompt")
	}
	for _, block := range req.Prompt {
		switch block.(type) {
		case acp.ContentBlockText, acp.ContentBlockImage:
		case nil:
			return fmt.Errorf("protocol: null prompt content")
		default:
			return fmt.Errorf("protocol: unsupported prompt content %q", block.Tag())
		}
	}
	delete(req.Meta, metaRouting)
	if len(req.Meta) == 0 {
		req.Meta = nil
	}
	*in = Input{PromptRequest: req, Mode: r.Mode, Reminders: r.Reminders}
	return nil
}
