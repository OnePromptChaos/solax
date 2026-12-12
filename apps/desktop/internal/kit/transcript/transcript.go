package transcript

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/austiecodes/solax/apps/desktop/internal/kit/text"
	"github.com/austiecodes/solax/apps/desktop/locales"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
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

// Live is the text of a message or a thought that the agent still streams.
type Live struct {
	Thought bool
	Text    string
}

func LiveItems[L ~struct {
	Thought bool
	Text    string
}](m map[string]L) map[string]Live {
	if len(m) == 0 {
		return nil
	}
	out := make(map[string]Live, len(m))
	for id, l := range m {
		out[id] = Live(l)
	}
	return out
}

type Block struct {
	start *protocol.Event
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

// step is a thought or a tool call. call holds the merged updates of a tool
// call; status is the status of either kind.
type step struct {
	id     string
	kind   stepKind
	text   string
	call   acp.SessionUpdateToolCallUpdate
	meta   protocol.ToolMeta
	status acp.ToolCallStatus
	took   time.Duration
}

func (s step) running() bool {
	return s.status == acp.ToolCallStatusPending || s.status == acp.ToolCallStatusInProgress
}

func eventBlocks(evs []protocol.Event, live map[string]Live, busy bool) []Block {
	var t builder
	started := map[string]time.Time{}
	itemWork := map[string]*protocol.Event{}
	var work *protocol.Event
	for i := range evs {
		e := &evs[i]
		if _, ok := protocol.StateOf(e.Update).(acp.StateUpdateRunning); ok || (work == nil && agentWork(e.Update)) {
			work = e
		}
		before := len(t.blocks)
		var origin *protocol.Event
		ends := false
		switch u := e.Update.(type) {
		case acp.SessionUpdateUserMessage:
			if text := strings.TrimSpace(protocol.Text(u.Content.Or(nil))); text != "" {
				t.blocks = append(t.blocks, Block{kind: blockUser, key: string(u.MessageID), text: text})
			}
			ends = true
		case acp.SessionUpdateAgentMessage:
			id := string(u.MessageID)
			content, done := u.Content.Get()
			if !done {
				started[id], itemWork[id] = e.At, work
				continue
			}
			origin = itemWork[id]
			if text := strings.TrimSpace(protocol.Text(content)); text != "" {
				t.blocks = append(t.blocks, Block{kind: blockReply, key: id, text: text})
			}
		case acp.SessionUpdateAgentThought:
			id := string(u.MessageID)
			content, done := u.Content.Get()
			if !done {
				started[id], itemWork[id] = e.At, work
				continue
			}
			origin = itemWork[id]
			text, d := strings.TrimSpace(protocol.Text(content)), took(started[id], e.At)
			if text != "" || d > 0 {
				t.addStep(step{id: id, kind: stepThought, text: text, status: acp.ToolCallStatusCompleted, took: d})
			}
		case acp.SessionUpdateToolCallUpdate:
			id := string(u.ToolCallID)
			if _, ok := started[id]; !ok {
				started[id], itemWork[id] = e.At, work
			}
			origin = itemWork[id]
			t.toolCall(u, took(started[id], e.At))
		case acp.SessionUpdateCompactionUpdate:
			if status, _ := u.Status.Get(); status == acp.CompactionStatusCompleted {
				t.note(Block{key: string(u.CompactionID), text: locales.Compacted()})
			}
		case acp.SessionUpdateNotice:
			if u.Severity != acp.NoticeSeverityInfo {
				t.note(Block{key: noteKey(*e), text: u.Title, warn: true})
			}
		case acp.SessionUpdateStateUpdate:
			if idle, ok := u.Value.(acp.StateUpdateIdle); ok {
				t.endTurn(idle)
				if end, ok := idle.Value.(acp.IdleStateUpdateError); ok && end.Error != nil {
					t.note(Block{key: "turn-" + e.TurnID, text: locales.TurnFailed(end.Error.Message), warn: true})
				}
				ends = true
			}
		case acp.SessionUpdateCustom:
			ends = protocol.LifecycleKind(u.SessionUpdate) == protocol.LifecycleExited
		}
		if len(t.blocks) > before {
			b := &t.blocks[before]
			if b.kind != blockUser {
				b.start = earlierEvent(origin, work)
			}
			if b.kind == blockReply {
				work = nil
			}
		}
		if ends {
			work = nil
		}
	}
	for _, id := range slices.Sorted(maps.Keys(live)) {
		l := live[id]
		start := earlierEvent(itemWork[id], work)
		switch {
		case l.Thought:
			before := len(t.blocks)
			t.addStep(step{id: id, kind: stepThought, text: l.Text, status: acp.ToolCallStatusInProgress})
			if len(t.blocks) > before {
				t.blocks[before].start = start
			}
		case strings.TrimSpace(l.Text) != "":
			t.blocks = append(t.blocks, Block{kind: blockReply, key: id, text: l.Text, live: true, start: start})
		}
	}
	if busy {
		if last := len(t.blocks) - 1; last >= 0 && t.blocks[last].kind == blockSteps {
			t.blocks[last].live = true
		}
	}
	for i := range t.blocks {
		if b := &t.blocks[i]; b.kind == blockSteps && slices.ContainsFunc(b.steps, step.running) {
			b.live = true
		}
	}
	return t.blocks
}

// agentWork reports whether u is a part of the work of the agent in a turn.
func agentWork(u acp.SessionUpdate) bool {
	switch u.(type) {
	case acp.SessionUpdateAgentMessage, acp.SessionUpdateAgentThought, acp.SessionUpdateToolCallUpdate,
		acp.SessionUpdateCompactionUpdate, acp.SessionUpdatePlanUpdate:
		return true
	}
	return false
}

func Activity(evs []protocol.Event, live map[string]Live) string {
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
}

type stepRef struct{ block, step int }

// endTurn ends the steps that still run when a turn ends.
func (t *builder) endTurn(idle acp.StateUpdateIdle) {
	status := acp.ToolCallStatusCancelled
	if _, ok := idle.Value.(acp.IdleStateUpdateEndTurn); ok {
		status = acp.ToolCallStatusCompleted
	}
	for i := range t.blocks {
		for j := range t.blocks[i].steps {
			if s := &t.blocks[i].steps[j]; s.running() {
				s.status = status
			}
		}
	}
}

// toolCall merges u into the step of its tool call. took is the time since
// the tool call started.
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
	if at, ok := t.stepAt[s.id]; ok {
		t.blocks[at.block].steps[at.step] = s
		return
	}
	last := len(t.blocks) - 1
	if last < 0 || t.blocks[last].kind != blockSteps {
		t.blocks = append(t.blocks, Block{kind: blockSteps, key: "steps-" + s.id})
		last++
	}
	if t.stepAt == nil {
		t.stepAt = map[string]stepRef{}
	}
	b := &t.blocks[last]
	t.stepAt[s.id] = stepRef{last, len(b.steps)}
	b.steps = append(b.steps, s)
}

func (t *builder) note(b Block) {
	b.kind = blockNote
	t.blocks = append(t.blocks, b)
}

func noteKey(e protocol.Event) string {
	return "note-" + string(e.SessionID) + "-" + strings.TrimSpace(e.At.Format(time.RFC3339Nano))
}

func took(from, to time.Time) time.Duration {
	if from.IsZero() || to.Before(from) {
		return 0
	}
	return to.Sub(from)
}

type lead struct {
	start *protocol.Event
	text  string
	steps []step
}

func ChatBlocks(msgs []protocol.Message, evs []protocol.Event, live map[string]Live, busy bool, stagedInputs ...protocol.PendingInput) []Block {
	var (
		leads   []lead
		pending lead
		tail    []Block
	)
	for _, b := range eventBlocks(evs, live, busy) {
		switch {
		case b.kind == blockSteps:
			if len(pending.steps) == 0 {
				pending.start = b.start
			}
			pending.steps = append(pending.steps, b.steps...)
		case b.kind == blockUser:
			if len(pending.steps) > 0 {
				leads = append(leads, pending)
				pending = lead{}
			}
		case b.kind == blockReply && !b.live:
			leads = append(leads, lead{earlierEvent(pending.start, b.start), b.text, pending.steps})
			pending = lead{}
		case b.kind == blockReply:
			tail = append(tail, b)
		}
	}

	staged := make(map[string]bool, len(stagedInputs))
	for _, in := range stagedInputs {
		if in.MessageID != "" {
			staged[in.MessageID] = true
		}
	}
	var out []Block
	inputs := chatInputEvents(msgs, evs)
	received := make(map[string]time.Time)
	insertWork := func(start *protocol.Event, blocks ...Block) {
		at := len(out)
		for start != nil && at > 0 && out[at-1].kind == blockUser {
			id := out[at-1].key
			if echo, ok := inputs[id]; ok {
				if echo <= start.Seq {
					break
				}
			} else if !start.At.IsZero() && !received[id].IsZero() && !received[id].After(start.At) {
				break
			} else if received[id].IsZero() || start.At.IsZero() {
				break
			}
			at--
		}
		out = slices.Insert(out, at, blocks...)
	}
	var carried lead
	carry := func(l lead) {
		if len(carried.steps) == 0 {
			carried.start = l.start
		}
		carried.steps = append(carried.steps, l.steps...)
	}
	take := func(live bool) []Block {
		steps := carried.steps
		carried = lead{}
		if len(steps) == 0 {
			return nil
		}
		live = live || slices.ContainsFunc(steps, step.running)
		return []Block{{kind: blockSteps, key: "steps-" + steps[0].id, steps: steps, live: live}}
	}
	walk := func(ls []lead) {
		for _, l := range ls {
			carry(l)
			if l.text == "" {
				start := carried.start
				insertWork(start, take(false)...)
			}
		}
	}
	next := 0
	for _, m := range msgs {
		switch m.Author.Kind {
		case "human":
			if staged[m.ID] {
				continue
			}
			received[m.ID] = m.CreatedAt
			out = append(out, Block{kind: blockUser, key: m.ID, text: m.Text})
		case "system":
			if m.Kind == "session_reset" {
				out = append(out, Block{kind: blockNote, key: m.ID, text: locales.SessionReset()})
			} else if ev, ok := childEvent(m.Update); ok {
				out = append(out, Block{kind: blockEvent, key: m.ID, ev: ev})
			} else {
				out = append(out, Block{kind: blockNote, key: m.ID, text: m.Text})
			}
		default:
			text := strings.TrimSpace(m.Text)
			reply := Block{kind: blockReply, key: m.ID, text: m.Text}
			k := slices.IndexFunc(leads[next:], func(l lead) bool { return l.text == text })
			if k < 0 {
				insertWork(nil, reply)
				continue
			}
			l := leads[next+k]
			walk(leads[next : next+k])
			carry(l)
			next += k + 1
			start := earlierEvent(carried.start, l.start)
			insertWork(start, append(take(false), reply)...)
		}
	}
	walk(leads[next:])
	carry(pending)
	start := carried.start
	insertWork(start, take(busy)...)
	for _, b := range tail {
		insertWork(earlierEvent(start, b.start), b)
	}
	return out
}

func earlierEvent(a, b *protocol.Event) *protocol.Event {
	switch {
	case a == nil:
		return b
	case b == nil:
		return a
	case a.Seq != 0 && b.Seq != 0:
		if a.Seq <= b.Seq {
			return a
		}
		return b
	case !a.At.IsZero() && !b.At.IsZero():
		if !b.At.Before(a.At) {
			return a
		}
		return b
	default:
		return a
	}
}

const legacyUserPrefix = "[user] "

func chatInputEvents(msgs []protocol.Message, evs []protocol.Event) map[string]uint64 {
	echoes := make(map[string][]uint64)
	for _, e := range evs {
		if u, ok := e.Update.(acp.SessionUpdateUserMessage); ok {
			if text := protocol.Text(u.Content.Or(nil)); text != "" {
				echoes[text] = append(echoes[text], e.Seq)
			}
		}
	}
	inputs := make(map[string]uint64)
	for _, m := range msgs {
		if m.Author.Kind != "human" {
			continue
		}
		key := m.Text
		if old := echoes[legacyUserPrefix+m.Text]; len(old) > 0 && (len(echoes[key]) == 0 || old[0] < echoes[key][0]) {
			key = legacyUserPrefix + m.Text
		}
		if seqs := echoes[key]; len(seqs) > 0 {
			inputs[m.ID] = seqs[0]
			echoes[key] = seqs[1:]
		}
	}
	return inputs
}

func TaskBlocks(j protocol.Task, evs []protocol.Event, live map[string]Live) []Block {
	blocks := eventBlocks(evs, live, j.State.Active())
	prompt := strings.TrimSpace(j.Prompt)
	if prompt != "" && !slices.ContainsFunc(blocks, func(b Block) bool { return b.kind == blockUser && b.text == prompt }) {
		blocks = slices.Insert(blocks, 0, Block{kind: blockUser, key: "prompt-" + j.ID, text: prompt})
	}
	if len(evs) == 0 && j.Result != "" {
		blocks = append(blocks, Block{kind: blockReply, key: "result-" + j.ID, text: j.Result})
	}
	if j.Error != "" {
		blocks = append(blocks, Block{kind: blockNote, key: "error-" + j.ID, text: j.Error, warn: true})
	}
	return blocks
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
