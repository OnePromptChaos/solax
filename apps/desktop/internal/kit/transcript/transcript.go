package transcript

import (
	"cmp"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/austiecodes/solax/apps/desktop/internal/kit/text"
	"github.com/austiecodes/solax/apps/desktop/locales"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/acp/v2/optional"
	"github.com/austiecodes/solax/pkg/protocol"
)

type blockKind int

const (
	blockUser blockKind = iota
	blockReply
	blockSteps
	blockNote
	blockEvent
	blockWorking
)

type Block struct {
	kind  blockKind
	key   string
	text  string
	steps []step
	live  bool
	warn  bool
	ev    chatEvent
}

type stepKind int

const (
	stepThought stepKind = iota
	stepTool
)

type step struct {
	id          string
	kind        stepKind
	text        string
	call        acp.SessionUpdateToolCallUpdate
	meta        protocol.ToolMeta
	status      acp.ToolCallStatus
	took        time.Duration
	placeholder bool
}

func (s step) running() bool {
	return s.status == acp.ToolCallStatusPending || s.status == acp.ToolCallStatusInProgress
}

func eventBlocks(evs []protocol.Event, live map[int]string, busy bool, pending ...protocol.PendingInput) []Block {
	staged := make(map[acp.MessageID]bool, len(pending))
	for _, in := range pending {
		if in.MessageID != "" {
			staged[acp.MessageID(in.MessageID)] = true
		}
		if in.ID != "" {
			staged[acp.MessageID(in.ID)] = true
		}
	}
	children := map[acp.SessionID]acp.SessionUpdateSubagentUpdate{}
	for _, e := range evs {
		if sub, ok := e.Update.(acp.SessionUpdateSubagentUpdate); ok {
			children[sub.SessionID] = sub
		}
	}
	var t builder
	reportedChildren := map[acp.SessionID]bool{}
	blockAt := map[string]time.Time{}
	thoughts := map[acp.MessageID]time.Time{}
	tools := map[acp.ToolCallID]time.Time{}
	turn := ""
	ended := false
	reported := false
	for i, e := range evs {
		if e.TurnID != "" && e.TurnID != turn {
			if turn != "" {
				t.endTurn(acp.StateUpdateIdle{})
			}
			turn, ended, reported = e.TurnID, false, false
		}
		chunk, streaming := live[i]
		switch u := e.Update.(type) {
		case acp.SessionUpdateUserMessage:
			reported = false
			body := userBody(u.Content.Or(nil), chunk)
			if !staged[u.MessageID] && body != "" {
				key := "user/" + string(u.MessageID)
				t.blocks = append(t.blocks, Block{kind: blockUser, key: key, text: body})
				blockAt[key] = e.At
			}
		case acp.SessionUpdateAgentMessage:
			body := strings.TrimSpace(protocol.Text(u.Content.Or(nil)) + chunk)
			if body != "" {
				key := "agent/" + string(u.MessageID)
				t.blocks = append(t.blocks, Block{kind: blockReply, key: key, text: body, live: streaming})
				blockAt[key] = e.At
			}
		case acp.SessionUpdateSessionMessage:
			body := strings.TrimSpace(protocol.Text(u.Content.Or(nil)) + chunk)
			if body == "" {
				continue
			}
			if ev, ok := childEvent(u, children); ok {
				if ev.kind == protocol.ChildTask || (ev.question == "" && ev.state != "pending") {
					ev.detail = body
				}
				if sid, _, ok := childSessionID(u, children); ok {
					reportedChildren[sid] = true
				}
				key := "child/" + string(u.MessageID)
				t.blocks = append(t.blocks, Block{kind: blockEvent, key: key, ev: ev})
				blockAt[key] = e.At
			} else if u.RecipientMessageID.IsZero() && (e.SessionID == "" || u.SenderSessionID.Or("") != e.SessionID) {
				key := "session/" + string(u.MessageID)
				t.note(Block{key: key, text: body})
				blockAt[key] = e.At
			}
		case acp.SessionUpdateAgentThought:
			id := "thought/" + string(u.MessageID)
			if u.Content.IsZero() {
				if _, ok := thoughts[u.MessageID]; !ok {
					thoughts[u.MessageID] = e.At
				}
				if !streaming {
					if _, ok := t.stepAt[id]; !ok {
						t.addStep(step{id: id, kind: stepThought, status: acp.ToolCallStatusCompleted, placeholder: true})
					}
					continue
				}
			}
			body := strings.TrimSpace(protocol.Text(u.Content.Or(nil)) + chunk)
			d := took(thoughts[u.MessageID], e.At)
			if body == "" && (d < time.Second || u.Content.IsNull() || len(u.Content.Or(nil)) == 0) {
				if at, ok := t.stepAt[id]; ok {
					t.blocks[at.block].steps[at.step] = step{id: id, kind: stepThought, status: acp.ToolCallStatusCompleted, placeholder: true}
					delete(t.open, at)
				} else if u.Content.IsZero() {
					t.addStep(step{id: id, kind: stepThought, status: acp.ToolCallStatusCompleted, placeholder: true})
				}
				continue
			}
			status := acp.ToolCallStatusCompleted
			if streaming {
				status = acp.ToolCallStatusInProgress
			}
			t.addStep(step{id: id, kind: stepThought, text: body, status: status, took: d})
			if at, ok := t.stepAt[id]; ok && !e.At.IsZero() {
				blockAt[t.blocks[at.block].key] = e.At
			}
		case acp.SessionUpdateToolCallUpdate:
			if _, ok := tools[u.ToolCallID]; !ok {
				tools[u.ToolCallID] = e.At
			}
			t.toolCall(u, took(tools[u.ToolCallID], e.At))
			if at, ok := t.stepAt[string(u.ToolCallID)]; ok && !e.At.IsZero() {
				blockAt[t.blocks[at.block].key] = e.At
			}
		case acp.SessionUpdateCompactionUpdate:
			if status, _ := u.Status.Get(); status == acp.CompactionStatusCompleted {
				t.note(Block{key: "compaction/" + string(u.CompactionID), text: locales.Compacted()})
			}
		case acp.SessionUpdateNotice:
			if u.Severity != acp.NoticeSeverityInfo {
				t.note(Block{key: "notice/" + strconv.Itoa(i), text: u.Title, warn: true})
			}
		case acp.SessionUpdateStateUpdate:
			switch st := u.Value.(type) {
			case acp.StateUpdateRunning:
				ended, reported = false, false
			case acp.StateUpdateRequiresAction:
				ended = true
			case acp.StateUpdateIdle:
				t.endTurn(st)
				if end, ok := st.Value.(acp.IdleStateUpdateError); ok && end.Error != nil && !reported {
					t.note(Block{key: "turn/" + strconv.Itoa(i), text: locales.TurnFailed(end.Error.Message), warn: true})
					reported = true
				}
				ended = true
			}
		case acp.SessionUpdateCustom:
			switch protocol.LifecycleKind(u.SessionUpdate) {
			case protocol.LifecycleExited:
				t.endTurn(acp.StateUpdateIdle{})
				ended = true
			case protocol.LifecycleReset:
				t.note(Block{key: "reset/" + strconv.Itoa(i), text: locales.SessionReset()})
			}
		}
	}
	if !busy || ended {
		t.endTurn(acp.StateUpdateIdle{})
	}
	t.prune()
	if busy && !ended {
		if last := len(t.blocks) - 1; last >= 0 && t.blocks[last].kind == blockSteps {
			t.blocks[last].live = true
		}
	}
	for i := range t.blocks {
		if b := &t.blocks[i]; b.kind == blockSteps && slices.ContainsFunc(b.steps, step.running) {
			b.live = true
		}
	}
	insertUnreportedChildren(&t.blocks, children, reportedChildren, blockAt)
	return t.blocks
}

func insertUnreportedChildren(blocks *[]Block, children map[acp.SessionID]acp.SessionUpdateSubagentUpdate, reported map[acp.SessionID]bool, blockAt map[string]time.Time) {
	type pendingChild struct {
		sid acp.SessionID
		ev  chatEvent
		at  time.Time
	}
	var pending []pendingChild
	for sid, sub := range children {
		if reported[sid] {
			continue
		}
		if ev, createdAt, ok := subagentEvent(sub); ok {
			pending = append(pending, pendingChild{sid: sid, ev: ev, at: createdAt})
		}
	}
	if len(pending) == 0 {
		return
	}
	slices.SortFunc(pending, func(a, b pendingChild) int {
		if c := a.at.Compare(b.at); c != 0 {
			return c
		}
		if c := cmp.Compare(a.ev.code, b.ev.code); c != 0 {
			return c
		}
		return cmp.Compare(string(a.sid), string(b.sid))
	})
	for _, ch := range pending {
		blk := Block{kind: blockEvent, key: "subagent/" + string(ch.sid), ev: ch.ev}
		pos := len(*blocks)
		if !ch.at.IsZero() {
			best := -1
			for i, b := range *blocks {
				if at := blockAt[b.key]; !at.IsZero() && !at.After(ch.at) {
					best = i + 1
				}
			}
			if best > 0 {
				pos = best
			}
		}
		*blocks = slices.Insert(*blocks, pos, blk)
		if !ch.at.IsZero() {
			blockAt[blk.key] = ch.at
		}
	}
}

func Activity(evs []protocol.Event, live map[int]string) string {
	if len(evs) == 0 {
		return ""
	}
	bs := eventBlocks(evs, live, true)
	if n := len(bs); n > 0 && bs[n-1].live && bs[n-1].kind == blockSteps {
		return text.Clip(stepsTitle(bs[n-1]), 72)
	}
	return ""
}

type builder struct {
	blocks []Block
	stepAt map[string]stepRef
	open   map[stepRef]bool
}

type stepRef struct{ block, step int }

func (t *builder) endTurn(idle acp.StateUpdateIdle) {
	status := acp.ToolCallStatusCancelled
	if _, ok := idle.Value.(acp.IdleStateUpdateEndTurn); ok {
		status = acp.ToolCallStatusCompleted
	}
	for at := range t.open {
		s := &t.blocks[at.block].steps[at.step]
		s.status = status
		if s.kind == stepTool {
			s.call.Status = optional.Of(status)
		}
	}
	clear(t.open)
}

func (t *builder) toolCall(u acp.SessionUpdateToolCallUpdate, took time.Duration) {
	id := string(u.ToolCallID)
	var call acp.SessionUpdateToolCallUpdate
	if at, ok := t.stepAt[id]; ok {
		call = t.blocks[at.block].steps[at.step].call
	}
	call = protocol.MergeToolCall(call, u)
	s := step{id: id, kind: stepTool, call: call, meta: protocol.ToolMetaOf(call), status: call.Status.Or(acp.ToolCallStatusPending)}
	if !s.running() {
		s.took = took
	}
	t.addStep(s)
}

func (t *builder) addStep(s step) {
	at, ok := t.stepAt[s.id]
	if ok {
		t.blocks[at.block].steps[at.step] = s
	} else {
		last := len(t.blocks) - 1
		if last < 0 || t.blocks[last].kind != blockSteps {
			t.blocks = append(t.blocks, Block{kind: blockSteps, key: "steps-" + s.id})
			last++
		}
		if t.stepAt == nil {
			t.stepAt = map[string]stepRef{}
		}
		b := &t.blocks[last]
		at = stepRef{last, len(b.steps)}
		t.stepAt[s.id] = at
		b.steps = append(b.steps, s)
	}
	if s.running() {
		if t.open == nil {
			t.open = map[stepRef]bool{}
		}
		t.open[at] = true
	} else {
		delete(t.open, at)
	}
}

func (t *builder) prune() {
	out := t.blocks[:0]
	for _, b := range t.blocks {
		if b.kind != blockSteps {
			out = append(out, b)
			continue
		}
		steps := b.steps[:0]
		for _, s := range b.steps {
			if !s.placeholder {
				steps = append(steps, s)
			}
		}
		if len(steps) == 0 {
			continue
		}
		b.steps = steps
		b.key = "steps-" + steps[0].id
		out = append(out, b)
	}
	t.blocks = out
}

func (t *builder) note(b Block) {
	b.kind = blockNote
	t.blocks = append(t.blocks, b)
}

func took(from, to time.Time) time.Duration {
	if from.IsZero() || to.Before(from) {
		return 0
	}
	return to.Sub(from)
}

func ChatBlocks(evs []protocol.Event, live map[int]string, busy bool, pending ...protocol.PendingInput) []Block {
	return eventBlocks(evs, live, busy, pending...)
}

func userBody(content []acp.ContentBlock, chunk string) string {
	body := strings.TrimSpace(protocol.Text(content) + chunk)
	n := len(protocol.Images(content))
	if n == 0 {
		return body
	}
	tag := "[image]"
	if n > 1 {
		tag = "[" + strconv.Itoa(n) + " images]"
	}
	if body == "" {
		return tag
	}
	return body + "\n" + tag
}

func TaskBlocks(j protocol.Task, evs []protocol.Event, live map[int]string, pending ...protocol.PendingInput) []Block {
	working := j.State.Active()
	var prompt, reply, failure bool
	for _, e := range evs {
		switch u := e.Update.(type) {
		case acp.SessionUpdateUserMessage:
			prompt = true
		case acp.SessionUpdateAgentMessage:
			reply = true
		case acp.SessionUpdateStateUpdate:
			switch st := u.Value.(type) {
			case acp.StateUpdateRunning:
				working, failure = j.State.Active(), false
			case acp.StateUpdateIdle:
				working = false
				failed, ok := st.Value.(acp.IdleStateUpdateError)
				failure = ok && failed.Error != nil
			case acp.StateUpdateRequiresAction:
				working = false
			}
		}
	}
	blocks := eventBlocks(evs, live, working, pending...)
	if !prompt && j.Prompt != "" {
		blocks = slices.Insert(blocks, 0, Block{kind: blockUser, key: "prompt-" + j.ID, text: j.Prompt})
	}
	if !reply && j.Result != "" {
		blocks = append(blocks, Block{kind: blockReply, key: "result-" + j.ID, text: j.Result})
	}
	if !failure && j.Error != "" {
		blocks = append(blocks, Block{kind: blockNote, key: "error-" + j.ID, text: j.Error, warn: true})
	}
	return WithWorking(blocks, working)
}

func WithWorking(blocks []Block, busy bool) []Block {
	if !busy {
		return blocks
	}
	if n := len(blocks); n > 0 && blocks[n-1].live && (blocks[n-1].kind == blockSteps || blocks[n-1].kind == blockReply) {
		return blocks
	}
	return append(blocks, Block{kind: blockWorking, key: "working"})
}

func toolVerb(st step) string {
	switch st.meta.Class {
	case protocol.ToolSubagent:
		return locales.ToolDelegated()
	case protocol.ToolScript:
		return locales.ToolRanScript()
	}
	switch st.call.Kind.Or(acp.ToolKindOther) {
	case acp.ToolKindExecute:
		return locales.ToolRan()
	case acp.ToolKindRead:
		return locales.ToolRead()
	case acp.ToolKindSearch:
		return locales.ToolSearched()
	case acp.ToolKindEdit, acp.ToolKindDelete, acp.ToolKindMove:
		return locales.ToolEdited()
	case acp.ToolKindFetch:
		return locales.ToolFetched()
	}
	return locales.ToolUsed(st.call.Name.Or(""))
}

func presentVerb(st step) string {
	switch st.meta.Class {
	case protocol.ToolSubagent:
		return locales.ToolDelegating()
	case protocol.ToolScript:
		return locales.ToolRunning()
	}
	switch st.call.Kind.Or(acp.ToolKindOther) {
	case acp.ToolKindExecute:
		return locales.ToolRunning()
	case acp.ToolKindRead:
		return locales.ToolReading()
	case acp.ToolKindSearch:
		return locales.ToolSearching()
	case acp.ToolKindEdit, acp.ToolKindDelete, acp.ToolKindMove:
		return locales.ToolEditing()
	case acp.ToolKindFetch:
		return locales.ToolFetching()
	}
	return locales.ToolUsing(st.call.Name.Or(""))
}

func toolArg(st step) string {
	if changes := fileChanges(st.call); len(changes) > 0 {
		paths := make([]string, len(changes))
		for i, c := range changes {
			paths[i] = string(changedPath(c))
		}
		return text.Clip(strings.Join(paths, ", "), 120)
	}
	var in map[string]any
	_ = json.Unmarshal(st.call.RawInput, &in)
	for _, k := range []string{"command", "cmd", "file_path", "path", "pattern", "query", "url", "description", "prompt"} {
		if v, ok := in[k].(string); ok && v != "" {
			return text.Clip(v, 120)
		}
	}
	if st.meta.Class == "" && st.call.Kind.Or(acp.ToolKindOther) == acp.ToolKindOther {
		return ""
	}
	return st.call.Name.Or("")
}

func toolOutput(call acp.SessionUpdateToolCallUpdate) string {
	return strings.TrimSpace(protocol.ToolText(call.Content.Or(nil)))
}

// fileChanges returns the changes in the diffs of a tool call.
func fileChanges(call acp.SessionUpdateToolCallUpdate) []acp.DiffChange {
	var out []acp.DiffChange
	for _, c := range call.Content.Or(nil) {
		d, ok := c.(acp.ToolCallContentDiff)
		if !ok {
			continue
		}
		for _, change := range d.Changes {
			if change != nil {
				out = append(out, change)
			}
		}
	}
	return out
}

// changedPath returns the path of the file after the change c.
func changedPath(c acp.DiffChange) acp.AbsolutePath {
	switch v := c.(type) {
	case acp.DiffChangeAdd:
		return v.Path
	case acp.DiffChangeDelete:
		return v.Path
	case acp.DiffChangeModify:
		return v.Path
	case acp.DiffChangeMove:
		return v.Path
	}
	return ""
}

// changeLine describes the change c, for example "modify /src/main.go".
func changeLine(c acp.DiffChange) string {
	if m, ok := c.(acp.DiffChangeMove); ok {
		return c.Tag() + " " + string(m.OldPath) + " → " + string(m.Path)
	}
	return c.Tag() + " " + string(changedPath(c))
}

func stepsTitle(b Block) string {
	if b.live {
		for _, s := range slices.Backward(b.steps) {
			if s.running() && s.kind == stepTool {
				return strings.TrimSpace(presentVerb(s) + " " + toolArg(s))
			}
		}
		if n := len(b.steps); n > 0 && b.steps[n-1].kind == stepThought && b.steps[n-1].running() {
			return locales.Thinking()
		}
		return locales.Working()
	}
	tools, thought := 0, time.Duration(0)
	for _, s := range b.steps {
		if s.kind == stepTool {
			tools++
		} else {
			thought += s.took
		}
	}
	if tools == 0 {
		return thoughtFor(thought)
	}
	return locales.ToolsUsed(tools)
}

func thoughtFor(d time.Duration) string {
	if d < time.Second {
		return locales.Thought()
	}
	return locales.ThoughtFor(seconds(d))
}

func seconds(d time.Duration) string {
	s := int(d.Round(time.Second) / time.Second)
	if s < 60 {
		return locales.DurationSeconds(s)
	}
	if s%60 == 0 {
		return locales.DurationMinutes(s / 60)
	}
	return locales.DurationMinutesSeconds(s/60, s%60)
}
