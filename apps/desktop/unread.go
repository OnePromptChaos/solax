package main

import (
	"slices"
	"time"

	"github.com/egoist/mygo"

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
	if d.watching(j.ID) {
		return
	}
	d.markUnread(j.ID)
	if !notify || d.focused || j.State == protocol.TaskCancelled {
		return
	}
	title, body := locales.NotifyDone(j.Agent), j.Title
	if j.State == protocol.TaskFailed {
		title = locales.NotifyFailed(j.Agent)
		if j.Error != "" {
			body += ": " + clip(j.Error, 140)
		}
	}
	d.notes.notify(j.ID, title, body)
}

func (d *desktop) markUnread(id string) {
	if !d.unread[id] {
		d.unread[id] = true
		d.unreadChanged()
	}
}

func (d *desktop) markRead(id string) {
	if d.unread[id] {
		delete(d.unread, id)
		d.unreadChanged()
	}
}

func (d *desktop) unreadChanged() {
	d.notes.badge(d.countTasks(func(j protocol.Task) bool { return j.State == protocol.TaskFailed && d.unread[j.ID] }))
	d.savePrefs()
}

func (d *desktop) setTasks(tasks []protocol.Task) {
	old := map[string]protocol.TaskState{}
	for _, j := range d.tasks {
		old[j.ID] = j.State
	}
	first := !d.loaded
	d.tasks, d.loaded = tasks, true
	for _, j := range tasks {
		if j.State.Active() {
			continue
		}
		if first {
			if seen := d.prefs.SeenAt; !seen.IsZero() && j.UpdatedAt.After(seen) {
				d.taskEnded(j, false)
			}
			continue
		}
		if prev, ok := old[j.ID]; !ok || prev.Active() {
			d.taskEnded(j, true)
		}
	}
	gone := false
	for id := range d.unread {
		if !slices.ContainsFunc(tasks, func(j protocol.Task) bool { return j.ID == id }) {
			delete(d.unread, id)
			gone = true
		}
	}
	if gone || first {
		d.unreadChanged()
	}
}

func (d *desktop) unreadIDs() []string {
	ids := make([]string, 0, len(d.unread))
	for id := range d.unread {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}

func (d *desktop) seenNow() time.Time {
	if d.loaded {
		return time.Now()
	}
	return d.prefs.SeenAt
}
