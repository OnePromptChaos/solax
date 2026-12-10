package transcript

import "strings"

type chatEvent struct {
	kind     string
	id       string
	code     string
	name     string
	state    string
	question string
}

func parseEvent(text string) (chatEvent, bool) {
	var ev chatEvent
	rest, ok := strings.CutPrefix(text, "[")
	if !ok {
		return ev, false
	}
	ev.kind, rest, ok = strings.Cut(rest, " ")
	if !ok || (ev.kind != "task" && ev.kind != "workflow") {
		return ev, false
	}
	rawID, rest, ok := strings.Cut(rest, "] ")
	if !ok || rawID == "" {
		return ev, false
	}
	ev.id, ev.code, _ = strings.Cut(rawID, " ")
	if ev.id == "" {
		return ev, false
	}
	if ev.kind == "task" {
		if rest, ok = strings.CutPrefix(rest, "agent "); !ok {
			return ev, false
		}
	}
	if name, q, ok := strings.Cut(rest, ": asks: "); ok && ev.kind == "workflow" {
		ev.name, ev.state, ev.question = name, "waiting", q
		return ev, true
	}
	i := strings.LastIndex(rest, ": ")
	if i < 0 {
		return ev, false
	}
	ev.name, ev.state = rest[:i], rest[i+2:]
	if strings.HasPrefix(ev.state, "cancelled") {
		ev.state = "cancelled"
	}
	return ev, true
}
