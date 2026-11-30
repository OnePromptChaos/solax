package route

import (
	"net/url"
	"testing"
)

func TestPaths(t *testing.T) {
	for _, tc := range []struct{ got, want string }{
		{Chat(), "/chat"},
		{Tasks(), "/tasks"},
		{Task("tsk_1"), "/tasks/tsk_1"},
		{Task("a/b c"), "/tasks/a%2Fb%20c"},
		{Workflows(), "/workflows"},
		{Workflow("wfl_1"), "/workflows/wfl_1"},
		{Workflow("fix-until-pass"), "/workflows/fix-until-pass"},
		{Workflow("../settings"), "/workflows/..%2Fsettings"},
		{Agents(), "/agents"},
		{Agent("coder"), "/agents?name=coder"},
		{Agent("a&b=c d"), "/agents?name=a%26b%3Dc+d"},
		{Projects(), "/projects"},
		{Project("prj_1"), "/projects?id=prj_1"},
		{Machines(), "/machines"},
		{Machine("mac_1"), "/machines?id=mac_1"},
		{Settings(), "/settings"},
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
		{Agent(odd), func(u *url.URL) string { return u.Query().Get("name") }},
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
		{"/tasks/a/b c", "a/b c", true},
		{"/tasks", "", false},
		{"/tasks/", "", false},
		{"/workflows/wfl_1", "", false},
	} {
		if id, ok := TaskID(tc.path); id != tc.id || ok != tc.ok {
			t.Errorf("TaskID(%q) = %q, %v, want %q, %v", tc.path, id, ok, tc.id, tc.ok)
		}
	}
	u, _ := url.Parse(Task("a/b c"))
	if id, ok := TaskID(u.Path); !ok || id != "a/b c" {
		t.Errorf("TaskID of Task(%q) = %q, %v", "a/b c", id, ok)
	}
}
