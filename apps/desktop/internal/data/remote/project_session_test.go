package remote

import (
	"testing"

	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/protocol"
)

func TestStartProjectSession(t *testing.T) {
	want := protocol.Task{
		ID: "one", SessionID: "runtime", ProjectID: "pr", TargetKind: protocol.TargetBot, BotID: "bt", RequestedBy: "human", State: protocol.TaskQueued,
	}
	sv := newServer(t, func(sv *server) { sv.taskReply = want })
	s, l, r := connected(t, sv)
	var got protocol.Task
	var replies []error
	target := SessionTarget{BotID: "bt"}
	s.StartProjectSession("pr", target, "first", nil, func(j protocol.Task, err error) {
		if cached, ok := s.Task(j.ID); !ok || cached != j {
			t.Errorf("task was not cached before the callback: %+v", cached)
		}
		got = j
		replies = append(replies, err)
	})
	for _, body := range []string{"first", "edited"} {
		var duplicate error
		s.StartProjectSession("pr", target, body, nil, func(_ protocol.Task, err error) { duplicate = err })
		if duplicate == nil {
			t.Fatalf("accepted concurrent launch with %q", body)
		}
	}
	l.until("project session", func() bool { return len(replies) == 1 })
	if replies[0] != nil || got != want || !s.TaskAccess(got).CanPrompt {
		t.Fatalf("task %+v, error %v", got, replies)
	}
	s.update(inSession("root-one", ev(1, protocol.AgentMessage("m", "response"))))
	if n := s.TaskSession(got).MessageCount(); n != 1 {
		t.Fatalf("task has %d messages, want 1", n)
	}
	s.SendTask(got, "continue", nil, func(err error) { replies = append(replies, err) })
	l.until("follow-up", func() bool { return len(replies) == 2 })
	if replies[1] != nil || len(r.errs) != 0 || len(s.data.drafts) != 0 {
		t.Fatalf("replies %v, errors %v, drafts %d", replies, r.errs, len(s.data.drafts))
	}
	sv.with(func() {
		setup := protocol.ACPSetup{Kind: "task", Project: "pr", Bot: "bt"}
		if len(sv.setup) != 1 || sv.setup[0] != setup || len(sv.resumes) != 0 || len(sv.prompts) != 2 {
			t.Errorf("setup %+v, resumes %+v, prompts %+v", sv.setup, sv.resumes, sv.prompts)
			return
		}
		for i, text := range []string{"first", "continue"} {
			req := sv.prompts[i]
			target, _, err := req.Meta.Get[protocol.ACPTarget](protocol.ACPTargetKey)
			if err != nil || target.SessionID != "" || req.SessionID != "root-one" || protocol.Text(req.Prompt) != text {
				t.Errorf("prompt %d: %+v, target %+v, error %v", i, req, target, err)
			}
		}
	})
}

func TestStartDirectProjectSession(t *testing.T) {
	want := protocol.Task{
		ID: "direct", SessionID: "runtime", ProjectID: "pr", TargetKind: protocol.TargetDirect, Runtime: protocol.KindClaude, RequestedBy: "human", State: protocol.TaskQueued,
	}
	sv := newServer(t, func(sv *server) { sv.taskReply = want })
	s, l, r := connected(t, sv)
	var got protocol.Task
	var doneErr error
	done := false
	s.StartProjectSession("pr", SessionTarget{Runtime: protocol.KindClaude, Model: "claude-opus-5-5", Effort: "xhigh"}, "hello", nil, func(j protocol.Task, err error) {
		got, doneErr, done = j, err, true
	})
	l.until("direct project session", func() bool { return done })
	if doneErr != nil || got != want || len(r.errs) != 0 {
		t.Fatalf("got %+v err %v errs %v", got, doneErr, r.errs)
	}
	sv.with(func() {
		setup := protocol.ACPSetup{Kind: "task", Project: "pr", Runtime: protocol.KindClaude, Model: "claude-opus-5-5", Effort: "xhigh"}
		if len(sv.setup) != 1 || sv.setup[0] != setup {
			t.Errorf("setup = %+v, want %+v", sv.setup, setup)
		}
	})
}

func TestProjectSessionRetryAfterReconnect(t *testing.T) {
	sv := newServer(t, func(sv *server) {
		sv.taskReply = protocol.Task{ID: "one", SessionID: "runtime", ProjectID: "pr", TargetKind: protocol.TargetBot, BotID: "bt", State: protocol.TaskRunning}
		sv.dropPrompt = true
	})
	s, l, _ := connected(t, sv)
	var replies []error
	start := func() {
		s.StartProjectSession("pr", SessionTarget{BotID: "bt"}, "first", nil, func(_ protocol.Task, err error) {
			replies = append(replies, err)
		})
	}
	start()
	l.until("connection loss", func() bool { return s.Conn().State == Disconnected && len(replies) == 1 })
	if replies[0] == nil || len(s.Tasks()) != 0 {
		t.Fatalf("lost prompt produced a task: %v, %+v", replies, s.Tasks())
	}
	l.until("reconnect", func() bool { return s.link != nil && s.link.ready })
	start()
	l.until("retry", func() bool { return len(replies) == 2 })
	if replies[1] != nil || len(s.Tasks()) != 1 {
		t.Fatalf("retry: %v, %+v", replies, s.Tasks())
	}
	sv.with(func() {
		if len(sv.setup) != 1 || len(sv.resumes) != 1 || sv.resumes[0].SessionID != "root-one" || len(sv.prompts) != 2 {
			t.Errorf("setup %+v, resumes %+v, prompts %+v", sv.setup, sv.resumes, sv.prompts)
			return
		}
		a, b := sv.prompts[0], sv.prompts[1]
		if a.SessionID != b.SessionID || a.IdempotencyKey == nil || b.IdempotencyKey == nil ||
			*a.IdempotencyKey == "" || *a.IdempotencyKey != *b.IdempotencyKey {
			t.Errorf("retry changed the request: %+v, %+v", a, b)
		}
		sv.taskReply.ID, sv.taskReply.SessionID = "two", "runtime-two"
	})
	start()
	l.until("new session with the same message", func() bool { return len(replies) == 3 })
	if replies[2] != nil || len(s.Tasks()) != 2 || sv.count(acp.AgentMethodsSessionNew) != 2 {
		t.Fatalf("new session: %v, %+v", replies, s.Tasks())
	}
	if first, second := s.taskRoot(s.Tasks()[1]), s.taskRoot(s.Tasks()[0]); first != "root-one" || second != "root-two" {
		t.Fatalf("unexpected roots %q, %q", first, second)
	}
}

func TestProjectSessionRejectsMissingInputAndWrongTarget(t *testing.T) {
	sv := newServer(t, func(sv *server) {
		sv.taskReply = protocol.Task{ID: "one", SessionID: "runtime", ProjectID: "pr", TargetKind: protocol.TargetBot, BotID: "other"}
	})
	s, l, r := connected(t, sv)
	var replies int
	failed := func(j protocol.Task, err error) {
		replies++
		if err == nil || j.ID != "" {
			t.Errorf("invalid session: task %+v, error %v", j, err)
		}
	}
	s.StartProjectSession("", SessionTarget{BotID: "bt"}, "first", nil, failed)
	s.StartProjectSession("pr", SessionTarget{}, "first", nil, failed)
	s.StartProjectSession("pr", SessionTarget{BotID: "bt"}, "   ", nil, failed)
	s.StartProjectSession("pr", SessionTarget{BotID: "bt"}, "first", nil, failed)
	l.until("rejected task", func() bool { return replies == 4 })
	if len(s.Tasks()) != 0 || len(r.errs) != 4 || sv.count(acp.AgentMethodsSessionNew) != 1 {
		t.Fatalf("tasks %+v, errors %v, sessions %d", s.Tasks(), r.errs, sv.count(acp.AgentMethodsSessionNew))
	}
}
