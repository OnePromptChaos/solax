package remote

import (
	"errors"
	"testing"
	"time"

	"github.com/austiecodes/solax/pkg/protocol"
)

func TestReloadKeepsPushes(t *testing.T) {
	s := New(newLoop(t).post)
	r := &record{}
	r.hook(s)
	s.link = newConnection()
	s.link.roots["chat/c"] = &attachment{}
	s.addSession("chat/c")
	now := time.Now()
	s.data.gen, s.data.syncing = 1, true

	s.push(push(t, "task", protocol.Task{ID: "t1", State: "running", UpdatedAt: now}))
	s.push(push(t, "task", protocol.Task{ID: "t1", State: "done", UpdatedAt: now.Add(2 * time.Second)}))
	s.afterSync(func() { s.update(chatEvent("c", "m3", 3)) })
	if len(s.Tasks()) != 0 || len(s.Session("chat/c").Events) != 0 {
		t.Fatalf("pushes applied during the reload: %v %v", s.Tasks(), s.Session("chat/c").Events)
	}

	s.synced(1, Snapshot{
		Tasks: []protocol.Task{{ID: "t1", State: "running", UpdatedAt: now.Add(time.Second)}},
	}, nil)
	if j, _ := s.Task("t1"); j.State != protocol.TaskDone {
		t.Fatalf("task after reload = %q, want done", j.State)
	}
	if m := s.Session("chat/c").Events; len(m) != 1 || message(m[0].Update).MessageID != "m3" {
		t.Fatalf("messages after reload = %v", m)
	}
	if s.data.syncing || s.data.held != nil {
		t.Fatal("still holding pushes after the reload")
	}

	s.synced(0, Snapshot{}, nil)
	if len(s.Tasks()) != 1 || len(s.Session("chat/c").Events) != 1 {
		t.Fatalf("stale snapshot applied: %v %v", s.Tasks(), s.Session("chat/c").Events)
	}

	s.data.gen, s.data.syncing = 2, true
	s.afterSync(func() { s.update(chatEvent("c", "m4", 4)) })
	s.synced(2, Snapshot{}, errors.New("offline"))
	if len(s.Session("chat/c").Events) != 2 || s.data.syncing || len(r.errs) != 1 {
		t.Fatalf("after a failed reload: messages %d syncing %v errors %v", len(s.Session("chat/c").Events), s.data.syncing, r.errs)
	}
	if !s.Loaded() || s.Conn().Err != nil {
		t.Fatalf("a failed later reload changed the connection: %+v", s.Conn())
	}
}

func TestOlderTaskPushIgnored(t *testing.T) {
	s := New(newLoop(t).post)
	now := time.Now()
	s.apply(push(t, "task", protocol.Task{ID: "t1", State: "done", UpdatedAt: now}))
	s.apply(push(t, "task", protocol.Task{ID: "t1", State: "running", UpdatedAt: now.Add(-time.Second)}))
	if j, _ := s.Task("t1"); j.State != protocol.TaskDone {
		t.Fatalf("task = %q, want done", j.State)
	}
}

func TestLegacyTranscriptPushIgnored(t *testing.T) {
	s := New(newLoop(t).post)
	s.Seed(Snapshot{Sessions: map[string]Session{"s": {}}})
	s.apply(push(t, "super.message", map[string]string{"id": "m", "text": "old"}))
	s.apply(push(t, "session.event", map[string]any{"session_id": "s", "event": ev(1, protocol.AgentMessage("a", "duplicate"))}))
	if len(s.Session("chat/c").Events) > 0 || len(s.Session("s").Events) > 0 {
		t.Fatal("accepted legacy transcript")
	}
}
