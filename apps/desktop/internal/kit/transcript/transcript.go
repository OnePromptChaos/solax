package transcript

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/austiecodes/solax/apps/desktop/internal/kit/text"
	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/ir"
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

type Live struct {
	Kind string
	Text string
}

func LiveItems[L ~struct{ Kind, Text string }](m map[string]L) map[string]Live {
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
	start *ir.Event
	kind  blockKind
	key   string
	text  string
	steps []step
	live  bool
	warn  bool
	ev    chatEvent
}

type step struct {
	id     string
	kind   ir.ItemKind
	text   string
	tool   *ir.ToolCall
	status ir.ItemStatus
	took   time.Duration
}

func (s step) running() bool { return s.status == ir.StatusInProgress }

func eventBlocks(evs []ir.Event, live map[string]Live, busy bool) []Block {
	var t builder
	started := map[string]time.Time{}
	itemWork := map[string]*ir.Event{}
	var work *ir.Event
	for i := range evs {
		e := &evs[i]
		item := e.Item()
		if e.Type() == ir.TurnStarted || (work == nil && item != nil && item.Kind != ir.ItemUserMessage) {
			work = e
		}
		before := len(t.blocks)
		var origin *ir.Event
		switch e.Type() {
		case ir.ItemStarted:
			if item == nil {
				continue
			}
			started[item.ID] = e.At
			itemWork[item.ID] = work
			if item.Kind == ir.ItemToolCall && item.Tool != nil {
				t.addStep(step{id: item.ID, kind: ir.ItemToolCall, tool: item.Tool, status: ir.StatusInProgress})
				origin = itemWork[item.ID]
			}
		case ir.ItemCompleted:
			if item != nil {
				origin = itemWork[item.ID]
				t.item(item, took(started[item.ID], e.At))
			}
		case ir.TurnCompleted:
			turn := e.Turn()
			t.endTurn(turn)
			if turn != nil && turn.Error != nil {
				t.note(Block{key: "turn-" + e.TurnID, text: locales.TurnFailed(turn.Error.Message), warn: true})
			}
		case ir.NoticeEmitted:
			if n := e.Notice(); n != nil && n.Level != "info" {
				t.note(Block{key: noteKey(*e), text: n.Message, warn: true})
			}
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
		if e.Type() == ir.TurnCompleted || e.Type() == ir.SessionExitedEvent {
			work = nil
		}
		if e.Type() == ir.ItemCompleted && item != nil && item.Kind == ir.ItemUserMessage {
			work = nil
		}
	}
	for _, id := range slices.Sorted(maps.Keys(live)) {
		l := live[id]
		start := earlierEvent(itemWork[id], work)
		switch l.Kind {
		case "reasoning":
			before := len(t.blocks)
			t.addStep(step{id: id, kind: ir.ItemReasoning, text: l.Text, status: ir.StatusInProgress})
			if len(t.blocks) > before {
				t.blocks[before].start = start
			}
		case "text":
			if strings.TrimSpace(l.Text) != "" {
				t.blocks = append(t.blocks, Block{kind: blockReply, key: id, text: l.Text, live: true, start: start})
			}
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

func Activity(evs []ir.Event, live map[string]Live) string {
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

func (t *builder) endTurn(turn *ir.Turn) {
	status := ir.StatusInterrupted
	if turn != nil && turn.Status == ir.TurnOK {
		status = ir.StatusCompleted
	}
	for i := range t.blocks {
		for j := range t.blocks[i].steps {
			if s := &t.blocks[i].steps[j]; s.running() {
				s.status = status
			}
		}
	}
}

func (t *builder) item(it *ir.Item, d time.Duration) {
	switch it.Kind {
	case ir.ItemUserMessage:
		if text := strings.TrimSpace(it.Text); text != "" {
			t.blocks = append(t.blocks, Block{kind: blockUser, key: it.ID, text: text})
		}
	case ir.ItemAgentMessage:
		if text := strings.TrimSpace(it.Text); text != "" {
			t.blocks = append(t.blocks, Block{kind: blockReply, key: it.ID, text: text})
		}
	case ir.ItemReasoning:
		if strings.TrimSpace(it.Text) != "" || d > 0 {
			t.addStep(step{id: it.ID, kind: ir.ItemReasoning, text: strings.TrimSpace(it.Text), status: it.Status, took: d})
		}
	case ir.ItemToolCall:
		if it.Tool != nil {
			t.addStep(step{id: it.ID, kind: ir.ItemToolCall, tool: it.Tool, status: it.Status, took: d})
		}
	case ir.ItemCompaction:
		t.note(Block{key: it.ID, text: locales.Compacted()})
	}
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

func noteKey(e ir.Event) string {
	return "note-" + string(e.SessionID) + "-" + strings.TrimSpace(e.At.Format(time.RFC3339Nano))
}

func took(from, to time.Time) time.Duration {
	if from.IsZero() || to.Before(from) {
		return 0
	}
	return to.Sub(from)
}

func ChatBlocks(msgs []protocol.Message, evs []ir.Event, live map[string]Live, busy bool, stagedInputs ...protocol.PendingInput) []Block {
	type lead struct {
		start *ir.Event
		text  string
		steps []step
	}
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
	insertWork := func(start *ir.Event, blocks ...Block) {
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
			} else if ev, ok := parseEvent(m.Text); ok {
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

func earlierEvent(a, b *ir.Event) *ir.Event {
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

func chatInputEvents(msgs []protocol.Message, evs []ir.Event) map[string]uint64 {
	echoes := make(map[string][]uint64)
	for _, e := range evs {
		if item := e.Item(); e.Type() == ir.ItemCompleted && item != nil && item.Kind == ir.ItemUserMessage {
			if text := item.Text; text != "" {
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

func TaskBlocks(j protocol.Task, evs []ir.Event, live map[string]Live) []Block {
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

func toolVerb(t *ir.ToolCall) string {
	switch t.Class {
	case ir.ToolShell:
		return locales.ToolRan()
	case ir.ToolFileRead:
		return locales.ToolRead()
	case ir.ToolFileSearch:
		return locales.ToolSearched()
	case ir.ToolFileChange:
		return locales.ToolEdited()
	case ir.ToolWeb:
		return locales.ToolFetched()
	case ir.ToolSubagent:
		return locales.ToolDelegated()
	case ir.ToolScript:
		return locales.ToolRanScript()
	}
	return locales.ToolUsed(t.Name)
}

func toolArg(t *ir.ToolCall) string {
	if len(t.Files) > 0 {
		paths := make([]string, len(t.Files))
		for i, f := range t.Files {
			paths[i] = f.Path
		}
		return text.Clip(strings.Join(paths, ", "), 120)
	}
	var in map[string]any
	_ = json.Unmarshal(t.Input, &in)
	for _, k := range []string{"command", "cmd", "file_path", "path", "pattern", "query", "url", "description", "prompt"} {
		if v, ok := in[k].(string); ok && v != "" {
			return text.Clip(v, 120)
		}
	}
	if t.Class == ir.ToolMCP || t.Class == ir.ToolOther {
		return ""
	}
	return t.Name
}

func stepsTitle(b Block) string {
	if b.live {
		for _, s := range slices.Backward(b.steps) {
			if s.running() && s.kind == ir.ItemToolCall {
				return strings.TrimSpace(presentVerb(s.tool) + " " + toolArg(s.tool))
			}
		}
		if n := len(b.steps); n > 0 && b.steps[n-1].kind == ir.ItemReasoning && b.steps[n-1].running() {
			return locales.Thinking()
		}
		return locales.Working()
	}
	tools, thought := 0, time.Duration(0)
	for _, s := range b.steps {
		if s.kind == ir.ItemToolCall {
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

func presentVerb(t *ir.ToolCall) string {
	switch t.Class {
	case ir.ToolShell, ir.ToolScript:
		return locales.ToolRunning()
	case ir.ToolFileRead:
		return locales.ToolReading()
	case ir.ToolFileSearch:
		return locales.ToolSearching()
	case ir.ToolFileChange:
		return locales.ToolEditing()
	case ir.ToolWeb:
		return locales.ToolFetching()
	case ir.ToolSubagent:
		return locales.ToolDelegating()
	}
	return locales.ToolUsing(t.Name)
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
