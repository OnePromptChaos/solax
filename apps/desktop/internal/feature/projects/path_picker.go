package projects

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/apps/desktop/internal/data/remote"
	"github.com/austiecodes/solax/apps/desktop/internal/kit/widget"
	"github.com/austiecodes/solax/pkg/client"
	"github.com/austiecodes/solax/pkg/protocol"
)

const pathLookupDelay = 300 * time.Millisecond

type pathQuery struct {
	machineID string
	parent    string
	filter    string
	valid     bool
}

type pathListing struct {
	names     []string
	truncated bool
}

type pathPicker struct {
	rem         *remote.State
	value       *ui.Signal[string]
	machineID   func() string
	suggestions *ui.Signal[[]string]
	cache       map[string]pathListing
	timer       func()
	request     uint64
}

func newPathPicker(rem *remote.State, value *ui.Signal[string], machineID func() string) *pathPicker {
	return &pathPicker{
		rem:         rem,
		value:       value,
		machineID:   machineID,
		suggestions: ui.NewSignalFunc([]string(nil), slices.Equal),
		cache:       map[string]pathListing{},
	}
}

func (p *pathPicker) View(placeholder string) *ui.TextInputElement {
	in := widget.AutocompleteField(p.value, placeholder, p.suggestions)
	focused := ui.NewSignal(false)
	in.OnFocus(func(on bool) { focused.Set(on) })
	ui.Watch(func() pathQuery {
		return pathQuery{machineID: p.machineID(), valid: focused.Get(), parent: p.value.Get()}
	}, func(q, _ pathQuery) {
		if !q.valid {
			p.close()
			return
		}
		q, ok := parsePathQuery(q.machineID, q.parent)
		if !ok {
			p.close()
			return
		}
		p.schedule(q)
	})
	ui.OnCleanup(func() { p.close() })
	return in
}

func (p *pathPicker) close() {
	if p.timer != nil {
		p.timer()
		p.timer = nil
	}
	p.request++
	p.suggestions.Set(nil)
}

func (p *pathPicker) schedule(q pathQuery) {
	if p.timer != nil {
		p.timer()
	}
	p.request++
	request := p.request
	key := q.machineID + "\x00" + q.parent
	if listing, ok := p.cache[key]; ok {
		p.show(q, listing)
		return
	}
	p.suggestions.Set(nil)
	p.timer = ui.Current().After(pathLookupDelay, func() {
		p.timer = nil
		p.load(q, key, request)
	})
}

func (p *pathPicker) load(q pathQuery, key string, request uint64) {
	p.rem.DoQuiet(func(ctx context.Context, c *client.Client) (func(), error) {
		list, err := c.MachineDirectories(ctx, q.machineID, protocol.DirectoryRequest{Path: q.parent})
		return func() {
			if request != p.request {
				return
			}
			names := make([]string, 0, len(list.Entries))
			for _, e := range list.Entries {
				if e.IsDirectory {
					names = append(names, e.Name)
				}
			}
			p.cache[key] = pathListing{names: names, truncated: list.HasMore}
			p.show(q, p.cache[key])
		}, err
	}, func(err error) {
		if request == p.request {
			p.suggestions.Set(nil)
		}
	})
}

func (p *pathPicker) show(q pathQuery, listing pathListing) {
	prefix := strings.ToLower(q.filter)
	current := strings.TrimSpace(p.value.Peek())
	out := make([]string, 0, len(listing.names))
	for _, name := range listing.names {
		if prefix != "" && !strings.HasPrefix(strings.ToLower(name), prefix) {
			continue
		}
		candidate := joinPath(q.parent, name)
		if candidate == current {
			continue
		}
		out = append(out, candidate)
	}
	p.suggestions.Set(out)
}

func parsePathQuery(machineID, value string) (pathQuery, bool) {
	if machineID == "" || value == "" || strings.ContainsAny(value, "\r\n\t") {
		return pathQuery{}, false
	}
	value = strings.TrimSpace(value)
	if value == "" {
		return pathQuery{}, false
	}
	if value == "~" {
		return pathQuery{machineID: machineID, parent: "~", valid: true}, true
	}
	if strings.HasPrefix(value, "~/") {
		rest := value[2:]
		if rest == "" {
			return pathQuery{machineID: machineID, parent: "~", valid: true}, true
		}
		at := strings.LastIndexByte(rest, '/')
		if at < 0 {
			return pathQuery{machineID: machineID, parent: "~", filter: rest, valid: true}, true
		}
		parent := "~/" + rest[:at]
		if parent == "~/" {
			parent = "~"
		}
		return pathQuery{machineID: machineID, parent: parent, filter: rest[at+1:], valid: true}, true
	}
	if !strings.HasPrefix(value, "/") {
		return pathQuery{}, false
	}
	if value == "/" {
		return pathQuery{machineID: machineID, parent: "/", valid: true}, true
	}
	at := strings.LastIndexByte(value, '/')
	if at == 0 {
		return pathQuery{machineID: machineID, parent: "/", filter: value[1:], valid: true}, true
	}
	if at == len(value)-1 {
		return pathQuery{machineID: machineID, parent: value[:at], valid: true}, true
	}
	return pathQuery{machineID: machineID, parent: value[:at], filter: value[at+1:], valid: true}, true
}

func joinPath(parent, name string) string {
	if parent == "~" {
		return "~/" + name
	}
	if parent == "/" {
		return "/" + name
	}
	return strings.TrimRight(parent, "/") + "/" + name
}
