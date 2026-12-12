package protocol

import (
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"fmt"
	"maps"

	acp "github.com/austiecodes/solax/pkg/acp/v2"
)

type InputMode string

const (
	ModePrompt    InputMode = "prompt"
	ModeSteer     InputMode = "steer"
	ModeFollowUp  InputMode = "follow_up"
	ModeNote      InputMode = "note"
	ModeInterrupt InputMode = "interrupt"
	ModeCommand   InputMode = "command"
)

type Input struct {
	acp.PromptRequest
	Mode      InputMode
	Reminders []string
}

type Image struct {
	MimeType string `json:"mime_type"`
	Data     string `json:"data"`
}

type Caps struct {
	Native   map[InputMode]bool `json:"native"`
	Requests bool               `json:"requests"`
	Deltas   bool               `json:"deltas"`
	Subagent bool               `json:"subagent"`
}

func Prompt(text, ref string, images ...Image) acp.PromptRequest {
	var in Input
	in.SetRef(ref)
	if text != "" || len(images) == 0 {
		in.Prompt = append(in.Prompt, textContent(text))
	}
	for _, img := range images {
		in.Prompt = append(in.Prompt, acp.NewContentBlock(acp.ContentBlockImage{Data: img.Data, MIMEType: acp.MediaType(img.MimeType)}))
	}
	return in.PromptRequest
}

func (in Input) Text() string { return blockText(in.Prompt) }

func (in Input) Images() []Image {
	var images []Image
	for _, block := range in.Prompt {
		if img, ok := block.As[acp.ContentBlockImage](); ok {
			images = append(images, Image{MimeType: string(img.MIMEType), Data: img.Data})
		}
	}
	return images
}

func (in *Input) SetRef(ref string) {
	in.IdempotencyKey = nil
	if ref != "" {
		in.IdempotencyKey = new(acp.IdempotencyKey(ref))
	}
}

func (in Input) Ref() string {
	if in.IdempotencyKey == nil {
		return ""
	}
	return string(*in.IdempotencyKey)
}

type routing struct {
	Mode      InputMode `json:"mode"`
	Reminders []string  `json:"reminders,omitzero"`
}

func (in Input) MarshalJSON() ([]byte, error) {
	req := in.PromptRequest
	req.Meta = maps.Clone(req.Meta)
	if err := req.Meta.Set(extension+"routing", routing{in.Mode, in.Reminders}); err != nil {
		return nil, err
	}
	if in.Mode == ModeInterrupt {
		return jsonv2.Marshal(acp.CancelSessionNotification{SessionID: req.SessionID, Meta: req.Meta})
	}
	if len(req.Prompt) == 0 {
		req.Prompt = []acp.ContentBlock{textContent("")}
	}
	return jsonv2.Marshal(req)
}

func (in *Input) UnmarshalJSON(data []byte) error {
	var req acp.PromptRequest
	if err := jsonv2.Unmarshal(data, &req); err != nil {
		return err
	}
	r, hasRoute, err := req.Meta.Get[routing](extension + "routing")
	if err != nil {
		return err
	}
	if !hasRoute && req.Prompt == nil {
		var old struct {
			Mode      InputMode
			Text, Ref string
			Images    []Image
			Reminders []string
		}
		if err := json.Unmarshal(data, &old); err != nil {
			return err
		}
		if old.Mode == "" && old.Text == "" && old.Ref == "" && len(old.Images) == 0 && len(old.Reminders) == 0 {
			return fmt.Errorf("missing prompt")
		}
		*in = Input{PromptRequest: Prompt(old.Text, old.Ref, old.Images...), Mode: old.Mode, Reminders: old.Reminders}
		return nil
	}
	if r.Mode == "" {
		r.Mode = ModePrompt
	}
	if r.Mode != ModeInterrupt && len(req.Prompt) == 0 {
		return fmt.Errorf("empty prompt")
	}
	for _, block := range req.Prompt {
		switch block.Variant().(type) {
		case acp.ContentBlockText, acp.ContentBlockImage:
		default:
			return fmt.Errorf("unsupported prompt content %q", block.Tag())
		}
	}
	delete(req.Meta, extension+"routing")
	if len(req.Meta) == 0 {
		req.Meta = nil
	}
	*in = Input{PromptRequest: req, Mode: r.Mode, Reminders: r.Reminders}
	return nil
}
