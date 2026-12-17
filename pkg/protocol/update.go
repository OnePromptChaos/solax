package protocol

import (
	"strings"

	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/acp/v2/optional"
)

func MessageChunk(id, text string) acp.SessionUpdate {
	return acp.SessionUpdateAgentMessageChunk{MessageID: acp.MessageID(id), Content: acp.ContentBlockText{Text: text}}
}

func ThoughtChunk(id, text string) acp.SessionUpdate {
	return acp.SessionUpdateAgentThoughtChunk{MessageID: acp.MessageID(id), Content: acp.ContentBlockText{Text: text}}
}

// MessageStart marks the start of an agent message with an update that has no
// content. Solax stores it to show how long the agent worked on the message.
func MessageStart(id string) acp.SessionUpdate {
	return acp.SessionUpdateAgentMessage{MessageID: acp.MessageID(id)}
}

// ThoughtStart marks the start of a thought, as MessageStart does for a
// message.
func ThoughtStart(id string) acp.SessionUpdate {
	return acp.SessionUpdateAgentThought{MessageID: acp.MessageID(id)}
}

func AgentMessage(id, text string) acp.SessionUpdate {
	return acp.SessionUpdateAgentMessage{MessageID: acp.MessageID(id), Content: textContent(text)}
}

func AgentThought(id, text string) acp.SessionUpdate {
	return acp.SessionUpdateAgentThought{MessageID: acp.MessageID(id), Content: textContent(text)}
}

// ClearAgentMessage retracts a provisional agent message by setting its
// content to null.
func ClearAgentMessage(id string) acp.SessionUpdate {
	return acp.SessionUpdateAgentMessage{MessageID: acp.MessageID(id), Content: optional.Null[[]acp.ContentBlock]()}
}

// ClearAgentThought retracts a provisional agent thought by setting its
// content to null.
func ClearAgentThought(id string) acp.SessionUpdate {
	return acp.SessionUpdateAgentThought{MessageID: acp.MessageID(id), Content: optional.Null[[]acp.ContentBlock]()}
}

func UserMessage(id, text string) acp.SessionUpdate {
	return acp.SessionUpdateUserMessage{MessageID: acp.MessageID(id), Content: textContent(text)}
}

func UserMessageBlocks(id string, blocks []acp.ContentBlock) acp.SessionUpdate {
	return acp.SessionUpdateUserMessage{MessageID: acp.MessageID(id), Content: optional.Of(blocks)}
}

func Plan(id, markdown string) acp.SessionUpdate {
	return acp.SessionUpdatePlanUpdate{
		Plan: acp.PlanUpdateContentMarkdown{PlanID: acp.PlanID(id), Content: markdown},
	}
}

// Compaction reports a compaction of the context window. failure is the error
// of a failed compaction.
func Compaction(id string, status acp.CompactionStatus, failure string) acp.SessionUpdate {
	u := acp.SessionUpdateCompactionUpdate{CompactionID: acp.CompactionID(id), Status: optional.Of(status)}
	if failure != "" {
		u.Error = optional.Of(failure)
	}
	return u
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
	return n
}

func NoticeCode(n acp.SessionUpdateNotice) string {
	code, _ := readMeta[string](n.Meta, metaCode)
	return code
}

// Text returns the text of the text blocks in content.
func Text(content []acp.ContentBlock) string {
	var b strings.Builder
	for _, block := range content {
		if t, ok := block.(acp.ContentBlockText); ok {
			b.WriteString(t.Text)
		}
	}
	return b.String()
}

// Images returns the image blocks in content.
func Images(content []acp.ContentBlock) []acp.ContentBlockImage {
	var out []acp.ContentBlockImage
	for _, block := range content {
		if img, ok := block.(acp.ContentBlockImage); ok {
			out = append(out, img)
		}
	}
	return out
}

func textContent(text string) optional.Value[[]acp.ContentBlock] {
	return optional.Of([]acp.ContentBlock{acp.ContentBlockText{Text: text}})
}
