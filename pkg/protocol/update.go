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

func MessageStart(id string) acp.SessionUpdate {
	return acp.SessionUpdateAgentMessage{MessageID: acp.MessageID(id)}
}

func ThoughtStart(id string) acp.SessionUpdate {
	return acp.SessionUpdateAgentThought{MessageID: acp.MessageID(id)}
}

func AgentMessage(id, text string) acp.SessionUpdate {
	return acp.SessionUpdateAgentMessage{MessageID: acp.MessageID(id), Content: textContent(text)}
}

func AgentThought(id, text string) acp.SessionUpdate {
	return acp.SessionUpdateAgentThought{MessageID: acp.MessageID(id), Content: textContent(text)}
}

func ClearAgentMessage(id string) acp.SessionUpdate {
	return acp.SessionUpdateAgentMessage{MessageID: acp.MessageID(id), Content: optional.Null[[]acp.ContentBlock]()}
}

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

func Compaction(id string, status acp.CompactionStatus, failure string) acp.SessionUpdate {
	u := acp.SessionUpdateCompactionUpdate{CompactionID: acp.CompactionID(id), Status: optional.Of(status)}
	if failure != "" {
		u.Error = optional.Of(failure)
	}
	return u
}

const NoticeInputDropped = "input_dropped"

const metaCode = metaPrefix + "code"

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

func Text(content []acp.ContentBlock) string {
	var b strings.Builder
	for _, block := range content {
		if t, ok := block.(acp.ContentBlockText); ok {
			b.WriteString(t.Text)
		}
	}
	return b.String()
}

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
