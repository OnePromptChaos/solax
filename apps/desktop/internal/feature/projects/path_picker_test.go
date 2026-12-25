package projects

import (
	"testing"
)

func TestParsePathQuery(t *testing.T) {
	tests := []struct {
		name, input, parent, filter string
	}{
		{name: "home", input: "~", parent: "~"},
		{name: "home slash", input: "~/", parent: "~"},
		{name: "home entry", input: "~/codes", parent: "~", filter: "codes"},
		{name: "nested entry", input: "~/codes/so", parent: "~/codes", filter: "so"},
		{name: "nested slash", input: "~/codes/", parent: "~/codes"},
		{name: "root", input: "/", parent: "/"},
		{name: "root entry", input: "/tmp", parent: "/", filter: "tmp"},
		{name: "absolute entry", input: "/var/li", parent: "/var", filter: "li"},
		{name: "absolute slash", input: "/var/", parent: "/var"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			q, ok := parsePathQuery("mac_1", tt.input)
			if !ok || !q.valid || q.machineID != "mac_1" || q.parent != tt.parent || q.filter != tt.filter {
				t.Fatalf("query = %+v, ok %v", q, ok)
			}
		})
	}
}

func TestParsePathQueryRejectsRelativeAndControlInput(t *testing.T) {
	for _, input := range []string{"", ".", "src/app", "~user/src", "~/src\n"} {
		if _, ok := parsePathQuery("mac_1", input); ok {
			t.Fatalf("accepted %q", input)
		}
	}
	if _, ok := parsePathQuery("", "~/src"); ok {
		t.Fatal("accepted a query without a machine")
	}
}

func TestJoinPath(t *testing.T) {
	for _, tt := range []struct {
		parent, name, want string
	}{
		{parent: "~", name: "codes", want: "~/codes"},
		{parent: "/", name: "tmp", want: "/tmp"},
		{parent: "/var", name: "log", want: "/var/log"},
		{parent: "~/codes", name: "solax", want: "~/codes/solax"},
	} {
		if got := joinPath(tt.parent, tt.name); got != tt.want {
			t.Fatalf("joinPath(%q, %q) = %q, want %q", tt.parent, tt.name, got, tt.want)
		}
	}
}
