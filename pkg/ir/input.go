package ir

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
	Mode      InputMode `json:"mode"`
	Text      string    `json:"text,omitempty"`
	Reminders []string  `json:"reminders,omitempty"`
	Images    []Image   `json:"images,omitempty"`
	Ref       string    `json:"ref"`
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
