package protocol

import (
	"strings"

	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/acp/v2/optional"
)

func MessageChunk(id, text string) acp.SessionUpdate {
	return acp.NewSessionUpdate(acp.SessionUpdateAgentMessageChunk{MessageID: acp.MessageID(id), Content: textBlock(text)})
}

func ThoughtChunk(id, text string) acp.SessionUpdate {
	return acp.NewSessionUpdate(acp.SessionUpdateAgentThoughtChunk{MessageID: acp.MessageID(id), Content: textBlock(text)})
}

// MessageStart marks the start of an agent message with an update that has no
// content. Solax stores it to show how long the agent worked on the message.
func MessageStart(id string) acp.SessionUpdate {
	return acp.NewSessionUpdate(acp.SessionUpdateAgentMessage{MessageID: acp.MessageID(id)})
}

// ThoughtStart marks the start of a thought, as MessageStart does for a
// message.
func ThoughtStart(id string) acp.SessionUpdate {
	return acp.NewSessionUpdate(acp.SessionUpdateAgentThought{MessageID: acp.MessageID(id)})
}

func AgentMessage(id, text string) acp.SessionUpdate {
	return acp.NewSessionUpdate(acp.SessionUpdateAgentMessage{MessageID: acp.MessageID(id), Content: textContent(text)})
}

func AgentThought(id, text string) acp.SessionUpdate {
	return acp.NewSessionUpdate(acp.SessionUpdateAgentThought{MessageID: acp.MessageID(id), Content: textContent(text)})
}

func UserMessage(id, text string) acp.SessionUpdate {
	return acp.NewSessionUpdate(acp.SessionUpdateUserMessage{MessageID: acp.MessageID(id), Content: textContent(text)})
}

func Plan(id, markdown string) acp.SessionUpdate {
	return acp.NewSessionUpdate(acp.SessionUpdatePlanUpdate{
		Plan: acp.NewPlanUpdateContent(acp.PlanUpdateContentMarkdown{PlanID: acp.PlanID(id), Content: markdown}),
	})
}

// Compaction reports a compaction of the context window. failure is the error
// of a failed compaction.
func Compaction(id string, status acp.CompactionStatus, failure string) acp.SessionUpdate {
	u := acp.SessionUpdateCompactionUpdate{CompactionID: acp.CompactionID(id), Status: optional.Of(status)}
	if failure != "" {
		u.Error = optional.Of(failure)
	}
	return acp.NewSessionUpdate(u)
}

// NoticeInputDropped is the code of the notice that reports an input that
// Solax could not send to the agent.
const NoticeInputDropped = "input_dropped"

const metaCode = metaPrefix + "code"

// Notice reports a condition to the user. code names the condition for
// programs, for example NoticeInputDropped.
func Notice(severity acp.NoticeSeverity, code, message string) acp.SessionUpdate {
	n := acp.SessionUpdateNotice{Severity: severity, Title: message}
	if code != "" {
		n.Meta = meta(metaCode, code)
	}
	return acp.NewSessionUpdate(n)
}

func NoticeCode(n acp.SessionUpdateNotice) string {
	code, _ := readMeta[string](n.Meta, metaCode)
	return code
}

// Text returns the text of the text blocks in content.
func Text(content []acp.ContentBlock) string {
	var b strings.Builder
	for _, block := range content {
		if t, ok := block.As[acp.ContentBlockText](); ok {
			b.WriteString(t.Text)
		}
	}
	return b.String()
}

func textBlock(text string) acp.ContentBlock {
	return acp.NewContentBlock(acp.ContentBlockText{Text: text})
}

func textContent(text string) optional.Value[[]acp.ContentBlock] {
	return optional.Of([]acp.ContentBlock{textBlock(text)})
}
