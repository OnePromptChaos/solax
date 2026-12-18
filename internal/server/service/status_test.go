package service

import (
	"fmt"
	"strings"
	"testing"

	"github.com/austiecodes/solax/internal/server/model"
)

func TestStatusChanges(t *testing.T) {
	mac := model.ListFactsRow{Object: "mch_1", Label: "machine mac", State: "online"}
	coder := model.ListFactsRow{Object: "agt_1", Label: "agent coder@mac (claude)", State: "online"}
	offline := func(f model.ListFactsRow) model.ListFactsRow { f.State = "offline"; return f }
	cases := []struct {
		name      string
		seen, now []model.ListFactsRow
		want      string
	}{
		{"no change", []model.ListFactsRow{mac, coder}, []model.ListFactsRow{mac, coder}, ""},
		{"offline", []model.ListFactsRow{mac, coder}, []model.ListFactsRow{offline(mac), offline(coder)},
			"[status] changes since your last input:\n- machine mac: offline\n- agent coder@mac (claude): offline"},
		{"new", []model.ListFactsRow{mac}, []model.ListFactsRow{mac, coder},
			"[status] changes since your last input:\n- agent coder@mac (claude): new, online"},
		{"removed", []model.ListFactsRow{mac, coder}, []model.ListFactsRow{mac},
			"[status] changes since your last input:\n- agent coder@mac (claude): removed"},
	}
	for _, c := range cases {
		if got := statusChanges(c.seen, c.now); got != c.want {
			t.Errorf("%s:\n got %q\nwant %q", c.name, got, c.want)
		}
	}
}

func TestStatusChangesBounded(t *testing.T) {
	var now []model.ListFactsRow
	for i := range statusMax + 5 {
		now = append(now, model.ListFactsRow{Object: fmt.Sprintf("agt_%d", i), Label: fmt.Sprintf("agent a%d@mac (pi)", i), State: "online"})
	}
	seen := []model.ListFactsRow{{Object: "mch_1", Label: "machine mac", State: "online"}}
	got := statusChanges(seen, now)
	lines := strings.Split(got, "\n")
	if len(lines) != 1+statusMax+1 || lines[len(lines)-1] != "- [+6 more; run: solax agent list]" {
		t.Fatalf("block has %d lines, last %q:\n%s", len(lines), lines[len(lines)-1], got)
	}
}
