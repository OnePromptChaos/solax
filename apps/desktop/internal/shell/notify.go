package shell

import (
	"slices"

	"github.com/egoist/mygo"

	"github.com/austiecodes/solax/apps/desktop/internal/kit/text"
	"github.com/austiecodes/solax/apps/desktop/internal/route"
	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/protocol"
)

func (s *Shell) TaskEnded(j protocol.Task, notify bool) {
	if !notify {
		if seen := s.inb.SeenAt(); seen.IsZero() || !j.UpdatedAt.After(seen) {
			return
		}
	}
	if s.watching(j.ID) {
		return
	}
	if s.inb.MarkUnread(j.ID) {
		s.updateBadge()
	}
	if !notify || s.focused || j.State == protocol.TaskCancelled {
		return
	}
	title, body := locales.NotifyDone(j.Agent), j.Title
	if j.State == protocol.TaskFailed {
		title = locales.NotifyFailed(j.Agent)
		if j.Error != "" {
			body += ": " + text.Clip(j.Error, 140)
		}
	}
	s.sendNote(j.ID, title, body)
}

func (s *Shell) TasksSynced(first bool) {
	tasks := s.rem.Tasks()
	gone := s.inb.Keep(func(id string) bool {
		return slices.ContainsFunc(tasks, func(j protocol.Task) bool { return j.ID == id })
	})
	if gone || first {
		s.updateBadge()
	}
}

func (s *Shell) openTask() (string, bool) { return route.TaskID(s.router.Path()) }

func (s *Shell) watching(id string) bool {
	open, ok := s.openTask()
	return s.focused && ok && open == id
}

func (s *Shell) markRead() {
	if id, ok := s.openTask(); ok && s.inb.MarkRead(id) {
		s.updateBadge()
	}
}

func (s *Shell) setFocused(f bool) {
	s.focused = f
	if f {
		s.markRead()
	}
}

func (s *Shell) updateBadge() {
	n := 0
	for _, j := range s.rem.Tasks() {
		if j.State == protocol.TaskFailed && s.inb.Unread(j.ID) {
			n++
		}
	}
	s.setBadge(n)
}

func (s *Shell) systemNote(taskID, title, body string) {
	if !mygo.NotificationsSupported() {
		return
	}
	gen := s.gen
	n := mygo.NewNotification(mygo.NotificationOptions{ID: "task/" + taskID, Group: "tasks", Title: title, Body: body})
	n.OnClick(func() {
		s.Update(func() {
			if s.gen == gen {
				s.router.Push(route.Task(taskID))
			}
			s.show()
		})
		n.Close()
	})
	go n.Show()
}
