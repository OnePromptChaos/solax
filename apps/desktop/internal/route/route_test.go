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

func TestFileTabAt(t *testing.T) {
	if got, want := FileTabAt("m1", "/repo/a.go", 0, 0), FileTab("m1", "/repo/a.go"); got != want {
		t.Fatalf("FileTabAt zero line/col = %q, want %q", got, want)
	}
	if got, want := FileTabAt("m1", "/repo/a.go", -3, -1), FileTab("m1", "/repo/a.go"); got != want {
		t.Fatalf("FileTabAt negative line/col = %q, want %q", got, want)
	}
	if got, want := FileTabAt("", "", 0, 0), File; got != want {
		t.Fatalf("FileTabAt empty = %q, want %q", got, want)
	}

	locLineOnly := FileTabAt("m1", "/repo/a.go", 42, 0)
	if m, p, line, col, ok := ParseFileTabAt(locLineOnly); !ok || m != "m1" || p != "/repo/a.go" || line != 42 || col != 0 {
		t.Fatalf("ParseFileTabAt(%q) = (%q, %q, %d, %d, %v)", locLineOnly, m, p, line, col, ok)
	}

	locFull := FileTabAt("m1", "/repo/dir with space/a#1?x=2.go", 42, 7)
	if m, p, line, col, ok := ParseFileTabAt(locFull); !ok || m != "m1" || p != "/repo/dir with space/a#1?x=2.go" || line != 42 || col != 7 {
		t.Fatalf("ParseFileTabAt(%q) = (%q, %q, %d, %d, %v)", locFull, m, p, line, col, ok)
	}
	// ParseFileTab stays backwards-compatible when line and col are present.
	if m, p, ok := ParseFileTab(locFull); !ok || m != "m1" || p != "/repo/dir with space/a#1?x=2.go" {
		t.Fatalf("ParseFileTab(%q) = (%q, %q, %v)", locFull, m, p, ok)
	}

	for _, tc := range []struct {
		loc         string
		machine     string
		path        string
		line, col   int
		ok          bool
	}{
		{"/file", "", "", 0, 0, true},
		{"/file?machine=m1&path=/a.go&line=abc&col=-5", "m1", "/a.go", 0, 0, true},
		{"/file?machine=m1&path=/a.go&line=0&col=0", "m1", "/a.go", 0, 0, true},
		{"/file?machine=m1&path=/a.go&line=12&col=bad", "m1", "/a.go", 12, 0, true},
		{"/file?machine=m1&path=/a.go&col=9", "m1", "/a.go", 0, 9, true},
		{"/diff?machine=m1&path=/a.go&line=10", "", "", 0, 0, false},
		{"://bad", "", "", 0, 0, false},
	} {
		m, p, line, col, ok := ParseFileTabAt(tc.loc)
		if m != tc.machine || p != tc.path || line != tc.line || col != tc.col || ok != tc.ok {
			t.Errorf("ParseFileTabAt(%q) = (%q, %q, %d, %d, %v), want (%q, %q, %d, %d, %v)",
				tc.loc, m, p, line, col, ok, tc.machine, tc.path, tc.line, tc.col, tc.ok)
		}
	}
}
