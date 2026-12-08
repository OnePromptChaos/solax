package work

import (
	"slices"
	"testing"
	"time"

	"github.com/austiecodes/solax/pkg/protocol"
)

func ids(items []Item) []string {
	var out []string
	for _, it := range items {
		out = append(out, it.ID())
	}
	return out
}

func TestSplit(t *testing.T) {
	now := time.Now()
	ago := func(m int) time.Time { return now.Add(-time.Duration(m) * time.Minute) }
	tasks := []protocol.Task{
		{ID: "t_run", State: "running", ProjectID: "p1", CreatedAt: ago(5)},
		{ID: "t_queued", State: "queued", ProjectID: "p2", CreatedAt: ago(1)},
		{ID: "t_failed_read", State: "failed", ProjectID: "p1", CreatedAt: ago(30), UpdatedAt: ago(20)},
		{ID: "t_failed_new", State: "failed", ProjectID: "p2", CreatedAt: ago(40), UpdatedAt: ago(2)},
		{ID: "t_done", State: "done", ProjectID: "p1", CreatedAt: ago(50), UpdatedAt: ago(10)},
		{ID: "k2", State: "running", ProjectID: "p3", WorkflowID: "w_live", CreatedAt: ago(3)},
		{ID: "k1", State: "done", ProjectID: "p1", WorkflowID: "w_live", CreatedAt: ago(8)},
		{ID: "k_orphan", State: "done", WorkflowID: "w_gone", CreatedAt: ago(60)},
	}
	runs := []protocol.Workflow{
		{ID: "w_live", State: "running", CreatedAt: ago(9)},
		{ID: "w_asks", State: "waiting", CreatedAt: ago(15), UpdatedAt: ago(4)},
		{ID: "w_failed", State: "failed", CreatedAt: ago(70), UpdatedAt: ago(65)},
	}
	unread := map[string]bool{"t_failed_new": true, "t_done": true, "w_failed": false}
	l := Split(tasks, runs, func(id string) bool { return unread[id] })

	if got, want := ids(l.Needs), []string{"t_failed_new", "w_asks"}; !slices.Equal(got, want) {
		t.Errorf("needs = %q, want %q", got, want)
	}
	if got, want := ids(l.Working), []string{"t_queued", "t_run", "w_live"}; !slices.Equal(got, want) {
		t.Errorf("working = %q, want %q", got, want)
	}
	if got, want := ids(l.Ended), []string{"t_done", "t_failed_read", "k_orphan", "w_failed"}; !slices.Equal(got, want) {
		t.Errorf("ended = %q, want %q", got, want)
	}
	live := l.Working[2]
	if got := []string{live.Tasks[0].ID, live.Tasks[1].ID}; !slices.Equal(got, []string{"k1", "k2"}) {
		t.Errorf("the tasks of the run = %q, want the oldest first", got)
	}
	if !l.Ended[0].Unread || l.Ended[1].Unread {
		t.Error("the unread flag is lost")
	}

	p1 := l.In("p1")
	if got, want := ids(p1.Working), []string{"t_run", "w_live"}; !slices.Equal(got, want) {
		t.Errorf("working in p1 = %q, want %q", got, want)
	}
	if got := ids(p1.Needs); len(got) != 0 {
		t.Errorf("needs in p1 = %q", got)
	}
	if got := ids(l.In("p3").Working); !slices.Equal(got, []string{"w_live"}) {
		t.Errorf("a run is not in the project of its second task: %q", got)
	}
	if got := ids(l.In("").Ended); len(got) != 4 {
		t.Errorf("all = %q", got)
	}
}
