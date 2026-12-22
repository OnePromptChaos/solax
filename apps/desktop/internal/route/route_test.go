package route

import (
	"net/url"
	"testing"
)

func TestPaths(t *testing.T) {
	for _, tc := range []struct{ got, want string }{
		{Task("tsk_1"), "/tasks/tsk_1"},
		{Task("a/b c"), "/tasks/a%2Fb%20c"},
		{Workflow("wfl_1"), "/workflows/wfl_1"},
		{Workflow("fix-until-pass"), "/workflows/fix-until-pass"},
		{Workflow("../settings"), "/workflows/..%2Fsettings"},
		{Bot("coder"), "/bots?id=coder"},
		{Bot("a&b=c d"), "/bots?id=a%26b%3Dc+d"},
		{SettingsSection(SettingsMachines), "/settings?section=machines"},
		{NewSessionIn(""), "/sessions/new"},
		{NewSessionIn("prj_1"), "/sessions/new?project=prj_1"},
		{Project("prj_1"), "/projects?id=prj_1"},
		{Machine("mac_1"), "/machines?id=mac_1"},
	} {
		if tc.got != tc.want {
			t.Errorf("got %q, want %q", tc.got, tc.want)
		}
	}
}

func TestValuesRoundTrip(t *testing.T) {
	const odd = "a/b?c#d&e=f g%h"
	for _, tc := range []struct {
		path string
		read func(*url.URL) string
	}{
		{Task(odd), func(u *url.URL) string { return u.Path[len("/tasks/"):] }},
		{Workflow(odd), func(u *url.URL) string { return u.Path[len("/workflows/"):] }},
		{NewSessionIn(odd), func(u *url.URL) string { return u.Query().Get("project") }},
		{Bot(odd), func(u *url.URL) string { return u.Query().Get("id") }},
		{Project(odd), func(u *url.URL) string { return u.Query().Get("id") }},
		{Machine(odd), func(u *url.URL) string { return u.Query().Get("id") }},
	} {
		u, err := url.Parse(tc.path)
		if err != nil {
			t.Fatalf("parse %q: %v", tc.path, err)
		}
		if got := tc.read(u); got != odd {
			t.Errorf("%q gives %q, want %q", tc.path, got, odd)
		}
	}
}

func TestTaskID(t *testing.T) {
	for _, tc := range []struct {
		path, id string
		ok       bool
	}{
		{"/tasks/tsk_1", "tsk_1", true},
		{Task("a/b c"), "a/b c", true},
		{Task("100%"), "100%", true},
		{"/tasks/a/b", "", false},
		{"/tasks/%zz", "", false},
		{"/tasks", "", false},
		{"/tasks/", "", false},
		{"/workflows/wfl_1", "", false},
	} {
		if id, ok := TaskID(tc.path); id != tc.id || ok != tc.ok {
			t.Errorf("TaskID(%q) = %q, %v, want %q, %v", tc.path, id, ok, tc.id, tc.ok)
		}
	}
}

func TestWorkflowRef(t *testing.T) {
	for _, tc := range []struct {
		path, ref string
		ok        bool
	}{
		{Workflow("wfl_1"), "wfl_1", true},
		{Workflow("fix until pass"), "fix until pass", true},
		{Workflow("../settings"), "../settings", true},
		{"/workflows", "", false},
		{"/workflows/", "", false},
		{Task("tsk_1"), "", false},
	} {
		if ref, ok := WorkflowRef(tc.path); ref != tc.ref || ok != tc.ok {
			t.Errorf("WorkflowRef(%q) = %q, %v, want %q, %v", tc.path, ref, ok, tc.ref, tc.ok)
		}
	}
}
