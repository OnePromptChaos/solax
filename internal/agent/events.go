package agent

import (
	"encoding/json"
	"encoding/json/jsontext"
	"strings"
	"unicode"

	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/acp/v2/optional"
	"github.com/austiecodes/solax/pkg/command"
	"github.com/austiecodes/solax/pkg/protocol"
)

func SessionStarted(ref protocol.SessionRef, model string, cmds []command.Command) []protocol.Event {
	return withSetup(protocol.Lifecycle{Kind: protocol.LifecycleStarted, Ref: &ref}, model, cmds)
}

func SessionReset(ref protocol.SessionRef, model string, cmds []command.Command) []protocol.Event {
	return withSetup(protocol.Lifecycle{Kind: protocol.LifecycleReset, Ref: &ref}, model, cmds)
}

func SessionUpdated(ref protocol.SessionRef, model string) []protocol.Event {
	return withSetup(protocol.Lifecycle{Kind: protocol.LifecycleUpdated, Ref: &ref}, model, nil)
}

func SessionExited(ref protocol.SessionRef, code int, reason string) protocol.Event {
	return lifecycle(protocol.Lifecycle{Kind: protocol.LifecycleExited, Ref: &ref, ExitCode: &code, Reason: reason})
}

func CommandStarted(id, text string) []protocol.Event {
	return []protocol.Event{protocol.NewEvent(id, protocol.Running(protocol.CauseInput)), protocol.NewEvent(id, protocol.UserMessage(id, text))}
}

func CommandEnded(id string) protocol.Event {
	return protocol.NewEvent(id, protocol.EndCommand())
}

func Commands(cmds []command.Command) protocol.Event {
	return protocol.NewEvent("", command.Update(cmds))
}

const maxSessionTitleRunes = 200

func NormalizeTitle(raw string) string {
	cleaned := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == '\u200b' || r == '\u200c' || r == '\u200d' || r == '\ufeff' {
			return ' '
		}
		return r
	}, raw)
	fields := strings.Fields(cleaned)
	if len(fields) == 0 {
		return ""
	}
	title := strings.Join(fields, " ")
	runes := []rune(title)
	if len(runes) > maxSessionTitleRunes {
		title = strings.TrimSpace(string(runes[:maxSessionTitleRunes]))
	}
	return title
}

func SessionTitle(raw string) (protocol.Event, bool) {
	title := NormalizeTitle(raw)
	if title == "" {
		return protocol.Event{}, false
	}
	return protocol.NewEvent("", acp.SessionUpdateSessionInfoUpdate{
		Title: optional.Of(title),
	}), true
}

func withSetup(l protocol.Lifecycle, model string, cmds []command.Command) []protocol.Event {
	var evs []protocol.Event
	if len(cmds) > 0 {
		evs = append(evs, Commands(cmds))
	}
	if model != "" {
		evs = append(evs, protocol.NewEvent("", protocol.ModelOption(model)))
	}
	return append(evs, lifecycle(l))
}

func lifecycle(l protocol.Lifecycle) protocol.Event { return protocol.NewEvent("", l.Update()) }

type Tools struct {
	Kinds   map[string]acp.ToolKind
	Classes map[string]protocol.ToolClass
}

func (t Tools) Call(id, name string, input json.RawMessage, m protocol.ToolMeta) acp.SessionUpdateToolCallUpdate {
	kind, ok := t.Kinds[name]
	if !ok {
		kind = acp.ToolKindOther
	}
	if m.Class == "" {
		m.Class = t.Classes[name]
	}
	call := acp.SessionUpdateToolCallUpdate{
		ToolCallID: acp.ToolCallID(id),
		Kind:       optional.Of(kind),
		Status:     optional.Of(acp.ToolCallStatusInProgress),
		RawInput:   jsontext.Value(input),
		Meta:       m.Meta(),
	}
	if name != "" {
		call.Name = optional.Of(name)
	}
	return call
}

type Tokens struct {
	Input, Output, CacheRead, CacheWrite int64
}

func (t *Tokens) Add(u Tokens) {
	t.Input += u.Input
	t.Output += u.Output
	t.CacheRead += u.CacheRead
	t.CacheWrite += u.CacheWrite
}

func (t Tokens) Usage() *acp.Usage {
	if t == (Tokens{}) {
		return nil
	}
	u := &acp.Usage{InputTokens: count(t.Input), OutputTokens: count(t.Output)}
	if t.CacheRead > 0 {
		u.CachedReadTokens = new(count(t.CacheRead))
	}
	if t.CacheWrite > 0 {
		u.CachedWriteTokens = new(count(t.CacheWrite))
	}
	u.TotalTokens = u.InputTokens + u.OutputTokens + count(t.CacheRead) + count(t.CacheWrite)
	return u
}

func count(n int64) uint64 { return uint64(max(n, 0)) }

const MaxToolOutput = 16 << 10

func CapOutput(s string) string {
	if len(s) <= MaxToolOutput {
		return s
	}
	cut := MaxToolOutput
	for cut > 0 && !utf8RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "\n…[truncated]"
}

func utf8RuneStart(b byte) bool { return b&0xC0 != 0x80 }

type textBlock struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

func TextOf(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var blocks []textBlock
	if json.Unmarshal(raw, &blocks) != nil {
		return ""
	}
	parts := make([]string, 0, len(blocks))
	for _, b := range blocks {
		if b.Type == "text" || b.Type == "" {
			parts = append(parts, b.Text)
		}
	}
	return strings.Join(parts, "\n")
}
