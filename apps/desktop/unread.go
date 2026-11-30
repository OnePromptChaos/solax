package main

import (
	"slices"

	"github.com/egoist/mygo"

	"github.com/austiecodes/solax/apps/desktop/internal/kit/text"
	"github.com/austiecodes/solax/apps/desktop/locales"
	"github.com/austiecodes/solax/pkg/protocol"
)

type notifier interface {
	notify(taskID, title, body string)
	badge(n int)
}

type noNotifier struct{}

func (noNotifier) notify(string, string, string) {}
func (noNotifier) badge(int)                     {}

type systemNotifier struct{ d *desktop }

func (s systemNotifier) notify(taskID, title, body string) {
	if !mygo.NotificationsSupported() {
		return
	}
	n := mygo.NewNotification(mygo.NotificationOptions{ID: "task/" + taskID, Group: "tasks", Title: title, Body: body})
	n.OnClick(func() {
		s.d.update(func() {
			s.d.openTask(taskID)
			s.d.showWindow()
		})
		n.Close()
	})
	go n.Show()
}

func (systemNotifier) badge(n int) { mygo.App.SetBadgeCount(n) }

func (d *desktop) taskEnded(j protocol.Task, notify bool) {
	if !notify {
		if seen := d.inb.SeenAt(); seen.IsZero() || !j.UpdatedAt.After(seen) {
			return
		}
	}
	if d.watching(j.ID) {
		return
	}
	if d.inb.MarkUnread(j.ID) {
		d.updateBadge()
	}
	if !notify || d.focused || j.State == protocol.TaskCancelled {
		return
	}
	title, body := locales.NotifyDone(j.Agent), j.Title
	if j.State == protocol.TaskFailed {
		title = locales.NotifyFailed(j.Agent)
		if j.Error != "" {
			body += ": " + text.Clip(j.Error, 140)
		}
	}
	d.notes.notify(j.ID, title, body)
}

func (d *desktop) tasksSynced(first bool) {
	tasks := d.rem.Tasks()
	gone := d.inb.Keep(func(id string) bool {
		return slices.ContainsFunc(tasks, func(j protocol.Task) bool { return j.ID == id })
	})
	if gone || first {
		d.updateBadge()
	}
}

func (d *desktop) updateBadge() {
	d.notes.badge(d.countTasks(func(j protocol.Task) bool { return j.State == protocol.TaskFailed && d.inb.Unread(j.ID) }))
}
