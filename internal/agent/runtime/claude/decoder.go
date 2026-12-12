package claude

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/austiecodes/solax/internal/agent"
	"github.com/austiecodes/solax/internal/agent/slash"
	"github.com/austiecodes/solax/pkg/command"
	"github.com/austiecodes/solax/pkg/protocol"
)

type Decoder struct {
	Kind      protocol.Kind
	Mode      string
	SessionID string
	Run       string

	model         string
	rich          []command.Command
	names         []string
	terminal      []string
	cmds          []command.Command
	modeSeen      bool
	resetPending  bool
	clearing      bool
	turns         int
	turn          string
	inputs        []input
	read          bool
	interrupted   bool
	steered       bool
	pendingSteers map[string]struct{}
	heldResult    *record
	segUsage      protocol.Usage

	block map[string]int
	seen  map[string]int
	tools map[string]*protocol.ToolCall
	paren map[string]string

	answerMsg  string
	answerTool bool
	answerText []string
}

func NewDecoder() *Decoder {
	return &Decoder{
		Kind: protocol.KindClaude, cmds: slices.Clone(builtinCommands),
		pendingSteers: map[string]struct{}{},
		block:         map[string]int{}, seen: map[string]int{}, tools: map[string]*protocol.ToolCall{}, paren: map[string]string{},
	}
}

func (d *Decoder) Commands() []command.Command { return slices.Clone(d.cmds) }

type input struct {
	id, text string
	uuid     string
	command  bool
	steer    bool
}

func (d *Decoder) NoteInput(id, text string) {
	d.inputs = append(d.inputs, input{id: id, text: text})
}

func (d *Decoder) NoteSteer(id, text, uuid string) {
	d.steered = true
	if uuid != "" {
		d.pendingSteers[uuid] = struct{}{}
	}
	d.inputs = append(d.inputs, input{id: id, text: text, uuid: uuid, steer: true})
}

func (d *Decoder) NoteCommand(id, text string) {
	if c, ok := command.Find(d.cmds, text); ok && c.Resets {
		d.clearing = true
	}
	d.inputs = append(d.inputs, input{id: id, text: text, command: true})
}

func (d *Decoder) Interrupted() { d.interrupted = true }

func (d *Decoder) Busy() bool { return d.turn != "" }

func (d *Decoder) TurnID() string { return d.turn }

type record struct {
	Type             string          `json:"type"`
	Subtype          string          `json:"subtype"`
	SessionID        string          `json:"session_id"`
	ParentToolUseID  string          `json:"parent_tool_use_id"`
	UUID             string          `json:"uuid"`
	CommandUUID      string          `json:"command_uuid"`
	State            string          `json:"state"`
	TerminalReason   string          `json:"terminal_reason"`
	UserMessageUUID  string          `json:"user_message_uuid"`
	UserMessageUUIDs []string        `json:"user_message_uuids"`
	Event            *streamEvent    `json:"event"`
	Message          json.RawMessage `json:"message"`
	StopReason       string          `json:"stop_reason"`
	Result           string          `json:"result"`
	IsError          bool            `json:"is_error"`
	Usage            *usage          `json:"usage"`
	TotalCostUSD     float64         `json:"total_cost_usd"`
	Errors           []string        `json:"errors"`
	Attempt          int             `json:"attempt"`
	MaxRetries       int             `json:"max_retries"`
	Error            json.RawMessage `json:"error"`
	APIMessageID     string          `json:"api_message_id"`
	PermissionMode   string          `json:"permissionMode"`
	IsReplay         bool            `json:"isReplay"`
	Model            string          `json:"model"`
	SlashCommands    []string        `json:"slash_commands"`
	TerminalOnly     []string        `json:"terminal_slash_commands"`
	Response         json.RawMessage `json:"response"`
}

type streamEvent struct {
	Type         string `json:"type"`
	Index        int    `json:"index"`
	Message      *message
	ContentBlock *struct {
		Type string `json:"type"`
	} `json:"content_block"`
	Delta *struct {
		Type     string `json:"type"`
		Text     string `json:"text"`
		Thinking string `json:"thinking"`
	} `json:"delta"`
}

type message struct {
	ID      string          `json:"id"`
	Role    string          `json:"role"`
	Content json.RawMessage `json:"content"`
}

type block struct {
	Type      string          `json:"type"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Text      string          `json:"text"`
	Thinking  string          `json:"thinking"`
	Input     json.RawMessage `json:"input"`
	ToolUseID string          `json:"tool_use_id"`
	Content   json.RawMessage `json:"content"`
	IsError   bool            `json:"is_error"`
}

type usage struct {
	InputTokens              int64 `json:"input_tokens"`
	OutputTokens             int64 `json:"output_tokens"`
	CacheReadInputTokens     int64 `json:"cache_read_input_tokens"`
	CacheCreationInputTokens int64 `json:"cache_creation_input_tokens"`
}

func (d *Decoder) Decode(rec []byte) ([]protocol.Event, error) {
	var r record
	if err := json.Unmarshal(rec, &r); err != nil {
		return nil, fmt.Errorf("claude: decode: %w", err)
	}
	switch r.Type {
	case "stream_event":
		return d.stream(r), nil
	case "assistant":
		return d.assistant(r), nil
	case "user":
		return d.user(r), nil
	case "result":
		return d.result(r), nil
	case "system":
		return d.system(r), nil
	case "control_response":
		return d.controlResponse(r), nil
	case "command_lifecycle":
		return d.commandLifecycle(r), nil
	case "conversation_reset":
		d.resetPending = true
		if d.turn == "" {
			return d.takeCommand(), nil
		}
	}
	return nil, nil
}

func (d *Decoder) takeCommand() []protocol.Event {
	if d.read || len(d.inputs) == 0 || !d.inputs[0].command {
		return nil
	}
	in := d.inputs[0]
	d.inputs = d.inputs[1:]
	d.read = true
	return []protocol.Event{agent.UserMessage(in.id, in.text)}
}

func (d *Decoder) open() []protocol.Event {
	if d.turn != "" {
		return nil
	}
	out := d.takeCommand()
	d.turns++
	d.turn = agent.RunScoped(d.Run, fmt.Sprintf("turn-%d", d.turns))
	d.resetAnswer()
	cause := protocol.CauseAuto
	if d.read {
		cause = protocol.CauseInput
	}
	d.read = false
	return append(out, agent.TurnStarted(d.turn, cause))
}

func (d *Decoder) stream(r record) []protocol.Event {
	e := r.Event
	if e == nil {
		return nil
	}
	out := d.open()
	msgID := r.APIMessageID
	switch e.Type {
	case "content_block_start":
		if e.ContentBlock == nil {
			return out
		}
		d.block[msgID] = e.Index
		id := fmt.Sprintf("%s:%d", msgID, e.Index)
		switch e.ContentBlock.Type {
		case "text":
			out = append(out, agent.ItemStarted(d.turn, protocol.Item{ID: id, ParentID: r.ParentToolUseID, Kind: protocol.ItemAgentMessage, Native: "text"}))
		case "thinking":
			out = append(out, agent.ItemStarted(d.turn, protocol.Item{ID: id, ParentID: r.ParentToolUseID, Kind: protocol.ItemReasoning, Native: "thinking"}))
		}
	case "content_block_delta":
		if e.Delta == nil {
			return out
		}
		id := fmt.Sprintf("%s:%d", msgID, e.Index)
		switch e.Delta.Type {
		case "text_delta":
			out = append(out, protocol.MessageChunk(d.turn, id, e.Delta.Text))
		case "thinking_delta":
			if e.Delta.Thinking != "" {
				out = append(out, protocol.ThoughtChunk(d.turn, id, e.Delta.Thinking))
			}
		}
	}
	return out
}

func (d *Decoder) assistant(r record) []protocol.Event {
	msgID, blocks, ok := content(r)
	if !ok {
		return nil
	}
	out := d.open()
	if r.ParentToolUseID == "" {
		d.trackAnswer(msgID, blocks)
	}
	for i, b := range blocks {
		idx, ok := d.block[msgID]
		if !ok || len(blocks) > 1 {
			idx = d.seen[msgID] + i
		}
		id := fmt.Sprintf("%s:%d", msgID, idx)
		switch b.Type {
		case "text":
			out = append(out, agent.ItemCompleted(d.turn, protocol.Item{ID: id, ParentID: r.ParentToolUseID, Kind: protocol.ItemAgentMessage, Text: b.Text, Native: "text"}))
		case "thinking", "redacted_thinking":
			out = append(out, agent.ItemCompleted(d.turn, protocol.Item{ID: id, ParentID: r.ParentToolUseID, Kind: protocol.ItemReasoning, Text: b.Thinking, Native: b.Type}))
		case "tool_use":
			call := &protocol.ToolCall{Name: b.Name, Class: agent.ClassOf(toolClass, b.Name), Input: b.Input}
			d.tools[b.ID] = call
			d.paren[b.ID] = r.ParentToolUseID
			out = append(out, agent.ItemStarted(d.turn, protocol.Item{ID: b.ID, ParentID: r.ParentToolUseID, Kind: protocol.ItemToolCall, Tool: call, Native: "tool_use"}))
		}
	}
	if !d.hasStream(msgID) {
		d.seen[msgID] += len(blocks)
	}
	return out
}

func content(r record) (id string, blocks []block, ok bool) {
	var m message
	if json.Unmarshal(r.Message, &m) != nil || json.Unmarshal(m.Content, &blocks) != nil {
		return "", nil, false
	}
	return m.ID, blocks, true
}

func (d *Decoder) hasStream(msgID string) bool {
	_, ok := d.block[msgID]
	return ok
}

func (d *Decoder) user(r record) []protocol.Event {
	if r.IsReplay {
		return d.replay(r)
	}
	_, blocks, ok := content(r)
	if !ok {
		return nil
	}
	var out []protocol.Event
	for _, b := range blocks {
		if b.Type != "tool_result" {
			continue
		}
		if r.ParentToolUseID == "" {
			d.resetAnswer()
		}
		call, ok := d.tools[b.ToolUseID]
		if !ok {
			call = &protocol.ToolCall{Class: protocol.ToolOther}
		}
		delete(d.tools, b.ToolUseID)
		res := *call
		res.Output = agent.CapOutput(agent.TextOf(b.Content))
		status := protocol.StatusCompleted
		if b.IsError {
			status = protocol.StatusFailed
		}
		parent := d.paren[b.ToolUseID]
		delete(d.paren, b.ToolUseID)
		out = append(out, agent.ItemCompleted(d.turn, protocol.Item{ID: b.ToolUseID, ParentID: parent, Kind: protocol.ItemToolCall, Status: status, Tool: &res, Native: "tool_result"}))
	}
	return out
}

func (d *Decoder) commandLifecycle(r record) []protocol.Event {
	if r.CommandUUID == "" {
		return nil
	}
	switch r.State {
	case "started":
		delete(d.pendingSteers, r.CommandUUID)
		d.absorbHeldResult()
	case "cancelled", "discarded", "refused":
		delete(d.pendingSteers, r.CommandUUID)
		d.dropSteerByUUID(r.CommandUUID)
		if len(d.pendingSteers) == 0 && d.heldResult != nil {
			held := *d.heldResult
			d.heldResult = nil
			return d.finishResult(held)
		}
	}
	return nil
}

func (d *Decoder) dropSteerByUUID(uuid string) {
	for i, in := range d.inputs {
		if in.uuid == uuid {
			d.inputs = append(d.inputs[:i], d.inputs[i+1:]...)
			return
		}
	}
}

func (d *Decoder) absorbHeldResult() {
	if d.heldResult == nil {
		return
	}
	d.addUsage(d.heldResult.Usage, d.heldResult.TotalCostUSD)
	d.heldResult = nil
}

func (d *Decoder) addUsage(u *usage, cost float64) {
	if u == nil {
		return
	}
	d.segUsage.Input += u.InputTokens
	d.segUsage.Output += u.OutputTokens
	d.segUsage.CacheRead += u.CacheReadInputTokens
	d.segUsage.CacheWrite += u.CacheCreationInputTokens
	d.segUsage.CostUSD += cost
}

func (d *Decoder) result(r record) []protocol.Event {
	out := d.open()
	for _, u := range r.UserMessageUUIDs {
		delete(d.pendingSteers, u)
	}
	if r.UserMessageUUID != "" {
		delete(d.pendingSteers, r.UserMessageUUID)
	}
	d.absorbHeldResult()
	if !d.interrupted && d.steered && (r.TerminalReason == "aborted_streaming" || r.TerminalReason == "aborted_tools") {
		if r.Usage != nil {
			d.addUsage(r.Usage, r.TotalCostUSD)
			cp := d.segUsage
			out = append(out, agent.UsageUpdated(d.turn, cp))
		}
		if r.TerminalReason == "aborted_tools" {
			for id, call := range d.tools {
				out = append(out, agent.ItemCompleted(d.turn, protocol.Item{ID: id, ParentID: d.paren[id], Kind: protocol.ItemToolCall, Status: protocol.StatusInterrupted, Tool: call}))
			}
			clear(d.tools)
			clear(d.paren)
		}
		d.resetAnswer()
		clear(d.block)
		clear(d.seen)
		return out
	}
	hasEcho := r.UserMessageUUID != "" || len(r.UserMessageUUIDs) > 0
	if !d.interrupted && !r.IsError && r.Subtype == "success" && len(d.pendingSteers) > 0 && hasEcho {
		cp := r
		d.heldResult = &cp
		return out
	}
	return append(out, d.finishResult(r)...)
}

func (d *Decoder) finishResult(r record) []protocol.Event {
	var out []protocol.Event
	var u *protocol.Usage
	if r.Usage != nil || d.segUsage != (protocol.Usage{}) {
		d.addUsage(r.Usage, r.TotalCostUSD)
		cp := d.segUsage
		u = &cp
		out = append(out, agent.UsageUpdated(d.turn, *u))
	}
	status, msg := protocol.TurnOK, ""
	switch {
	case d.interrupted:
		status = protocol.TurnInterrupted
	case r.IsError || r.Subtype != "success":
		status = protocol.TurnFailed
		msg = r.Result
		if msg == "" && len(r.Errors) > 0 {
			msg = r.Errors[0]
		}
		if msg == "" {
			msg = r.Subtype
		}
	}
	for id, call := range d.tools {
		out = append(out, agent.ItemCompleted(d.turn, protocol.Item{ID: id, ParentID: d.paren[id], Kind: protocol.ItemToolCall, Status: protocol.StatusInterrupted, Tool: call}))
	}
	clear(d.tools)
	clear(d.paren)
	if status == protocol.TurnOK && r.StopReason != "tool_use" {
		msg = r.Result
		if msg == "" {
			msg = d.answer()
		}
	}
	out = append(out, agent.TurnCompleted(d.turn, status, msg, u))
	d.turn, d.interrupted, d.clearing, d.steered = "", false, false, false
	d.heldResult, d.segUsage = nil, protocol.Usage{}
	clear(d.pendingSteers)
	d.resetAnswer()
	clear(d.block)
	clear(d.seen)
	return out
}

func (d *Decoder) resetAnswer() {
	d.answerMsg, d.answerTool, d.answerText = "", false, nil
}

func (d *Decoder) trackAnswer(msgID string, blocks []block) {
	if msgID == "" || msgID != d.answerMsg {
		d.answerMsg = msgID
		d.answerTool = false
		d.answerText = nil
	}
	for _, b := range blocks {
		switch b.Type {
		case "tool_use":
			d.answerTool = true
			d.answerText = nil
		case "text":
			if !d.answerTool && b.Text != "" {
				d.answerText = append(d.answerText, b.Text)
			}
		}
	}
}

func (d *Decoder) answer() string {
	if d.answerTool {
		return ""
	}
	return strings.Join(d.answerText, "\n")
}

func (d *Decoder) replay(r record) []protocol.Event {
	if r.UUID != "" {
		delete(d.pendingSteers, r.UUID)
	}
	if len(d.inputs) == 0 {
		return nil
	}
	var out []protocol.Event
	n := d.stale(r)
	for _, in := range d.inputs[:n] {
		out = append(out, agent.UserMessage(in.id, in.text))
	}
	in := d.inputs[n]
	d.inputs = d.inputs[n+1:]
	if in.uuid != "" {
		delete(d.pendingSteers, in.uuid)
	}
	if in.steer {
		d.absorbHeldResult()
	}
	if d.turn == "" {
		d.read = true
	}
	return append(out, agent.ItemCompleted(d.turn, protocol.Item{ID: in.id, Kind: protocol.ItemUserMessage, Text: in.text}))
}

func (d *Decoder) stale(r record) int {
	if !d.inputs[0].command {
		return 0
	}
	texts := replayTexts(r)
	for i, in := range d.inputs {
		if in.command {
			continue
		}
		if slices.Contains(texts, strings.TrimSpace(in.text)) {
			return i
		}
		return 0
	}
	return 0
}

func replayTexts(r record) []string {
	var m message
	if json.Unmarshal(r.Message, &m) != nil {
		return nil
	}
	var text string
	if json.Unmarshal(m.Content, &text) == nil {
		return []string{strings.TrimSpace(text)}
	}
	var blocks []block
	if json.Unmarshal(m.Content, &blocks) != nil {
		return nil
	}
	var out []string
	for _, b := range blocks {
		if b.Type == "text" {
			out = append(out, strings.TrimSpace(b.Text))
		}
	}
	return out
}

func (d *Decoder) system(r record) []protocol.Event {
	switch r.Subtype {
	case "init":
		return d.init(r)
	case "compact_boundary":
		out := d.open()
		return append(out, agent.ItemCompleted(d.turn, protocol.Item{ID: agent.RunScoped(d.Run, fmt.Sprintf("compact-%d", d.turns)), Kind: protocol.ItemCompaction, Native: "compact_boundary"}))
	case "api_retry":
		return []protocol.Event{agent.Notice(d.turn, "warn", "retry", fmt.Sprintf("API retry %d/%d", r.Attempt, r.MaxRetries))}
	}
	return nil
}

func (d *Decoder) init(r record) []protocol.Event {
	if r.Model != "" {
		d.model = r.Model
	}
	if r.SlashCommands != nil {
		d.names = r.SlashCommands
	}
	d.terminal = r.TerminalOnly
	var out []protocol.Event
	reset := false
	if r.SessionID != "" {
		moved := d.SessionID != "" && r.SessionID != d.SessionID
		reset = d.resetPending || (moved && d.clearing)
		if reset || d.SessionID == "" {
			d.SessionID = r.SessionID
		}
		if reset {
			d.resetPending, d.clearing = false, false
		}
	}
	if reset {
		d.cmds = d.commands()
		out = append(out, agent.SessionReset(d.ref(), d.model, d.Commands()))
	} else {
		out = append(out, d.refresh()...)
	}
	if d.Mode != "" && !d.modeSeen && r.PermissionMode != "" {
		d.modeSeen = true
		if r.PermissionMode != d.Mode {
			out = append(out, agent.Notice(d.turn, "warn", "permission_mode", fmt.Sprintf(
				"Claude Code runs in %s mode, not %s. Its settings, account or model can cause this. Solax approves each permission request.",
				r.PermissionMode, d.Mode)))
		}
	}
	return out
}

func (d *Decoder) controlResponse(r record) []protocol.Event {
	cmds, ok := initCommands(r.Response)
	if !ok {
		return nil
	}
	d.rich = cmds
	return d.refresh()
}

func (d *Decoder) ref() protocol.SessionRef {
	return protocol.SessionRef{Kind: d.Kind, NativeID: d.SessionID}
}

func (d *Decoder) refresh() []protocol.Event {
	cmds := d.commands()
	if reflect.DeepEqual(cmds, d.cmds) {
		return nil
	}
	d.cmds = cmds
	return []protocol.Event{agent.SessionUpdated(d.ref(), d.model, d.Commands())}
}

func (d *Decoder) commands() []command.Command {
	var all []command.Command
	if d.rich != nil {
		all = command.Merge(d.rich, builtinCommands)
	} else {
		all = command.Merge(builtinCommands, commandsFromNames(d.names))
	}
	if len(d.terminal) > 0 {
		term := make([]command.Command, 0, len(d.terminal))
		for _, raw := range d.terminal {
			name := strings.TrimPrefix(strings.TrimSpace(raw), "/")
			if name == "" || strings.HasPrefix(name, "__") {
				continue
			}
			term = append(term, slash.Terminal(name, ""))
		}
		all = command.Merge(all, term)
		for i := range all {
			if slices.ContainsFunc(d.terminal, func(name string) bool {
				return strings.EqualFold(strings.TrimPrefix(strings.TrimSpace(name), "/"), all[i].Name)
			}) {
				all[i].Unsupported = command.UnsupportedTerminal
			}
		}
	}
	return all
}

func initCommands(raw json.RawMessage) ([]command.Command, bool) {
	var res struct {
		Subtype   string `json:"subtype"`
		RequestID string `json:"request_id"`
		Response  struct {
			Commands []struct {
				Name         string   `json:"name"`
				Description  string   `json:"description"`
				ArgumentHint string   `json:"argumentHint"`
				Aliases      []string `json:"aliases"`
				Builtin      bool     `json:"builtin"`
			} `json:"commands"`
		} `json:"response"`
	}
	if json.Unmarshal(raw, &res) != nil || res.RequestID != initRequestID || res.Subtype != "success" || len(res.Response.Commands) == 0 {
		return nil, false
	}
	out := make([]command.Command, 0, len(res.Response.Commands))
	for _, c := range res.Response.Commands {
		name := strings.TrimPrefix(strings.TrimSpace(c.Name), "/")
		if name == "" || strings.HasPrefix(name, "__") {
			continue
		}
		cmd := command.Command{
			Name:        name,
			Description: strings.TrimSpace(c.Description),
			ArgsHint:    strings.TrimSpace(c.ArgumentHint),
			Aliases:     c.Aliases,
			Source:      command.SourceSkill,
		}
		if c.Builtin {
			cmd.Source = command.SourceBuiltin
		}
		if strings.EqualFold(name, "clear") {
			cmd.Scope, cmd.Resets = command.ScopeSuper, true
		}
		out = append(out, cmd)
	}
	return out, true
}

func commandsFromNames(names []string) []command.Command {
	out := make([]command.Command, 0, len(names))
	for _, raw := range names {
		name := strings.TrimPrefix(strings.TrimSpace(raw), "/")
		if name == "" || strings.HasPrefix(name, "__") {
			continue
		}
		c := command.Command{Name: name, Source: command.SourceBuiltin}
		if strings.EqualFold(name, "clear") {
			c.Scope, c.Resets = command.ScopeSuper, true
		}
		out = append(out, c)
	}
	return out
}
