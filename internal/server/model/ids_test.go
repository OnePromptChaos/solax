package model

import (
	"strings"
	"testing"
	"time"
)

func TestNewIDAtSorts(t *testing.T) {
	times := []time.Time{
		time.Unix(0, 0),
		time.Unix(0, 1_000_000),
		time.Unix(0, 999_999_000),
		time.Unix(1_700_000_000, 0),
	}
	var prev string
	for _, ts := range times {
		for range 3 {
			id := NewIDAt(PrefixTask, ts)
			if prev != "" && id <= prev {
				t.Fatalf("ID %q does not sort after %q", id, prev)
			}
			if !strings.HasPrefix(id, PrefixTask+"_") {
				t.Fatalf("task ID %q has the wrong prefix", id)
			}
		}
		prev = NewIDAt(PrefixTask, ts)
	}
}

func TestNewIDAtFixedWidth(t *testing.T) {
	want := len("ses_") + idTimeWidth + 16
	for _, ts := range []time.Time{time.Unix(0, 0), time.Now()} {
		if got := len(NewIDAt(PrefixSession, ts)); got != want {
			t.Fatalf("%s: len = %d, want %d", ts.UTC().Format(time.RFC3339), got, want)
		}
	}
}

func TestPrefixesAreDistinct(t *testing.T) {
	seen := map[string]bool{}
	for _, p := range []string{PrefixOwner, PrefixClient, PrefixMachine, PrefixAgent, PrefixMessage, PrefixSession, PrefixTask, PrefixInput, PrefixWorkflow, PrefixProject, PrefixChat} {
		if p == "" || seen[p] {
			t.Fatalf("prefix %q is empty or repeated", p)
		}
		seen[p] = true
	}
}
