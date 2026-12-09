package protocol

import "testing"

func TestTaskCodeAndParse(t *testing.T) {
	if got := TaskCode(12, "tsk_1"); got != "T-12" {
		t.Fatalf("TaskCode(12) = %q, want T-12", got)
	}
	if got := TaskCode(0, "tsk_1"); got != "tsk_1" {
		t.Fatalf("TaskCode(0) = %q, want tsk_1", got)
	}
	for _, tc := range []struct {
		in   string
		want int
		ok   bool
	}{
		{"T-12", 12, true},
		{"t-7", 7, true},
		{"#42", 42, true},
		{"3", 3, true},
		{" T-9 ", 9, true},
		{"0", 0, false},
		{"T-0", 0, false},
		{"T--1", 0, false},
		{"tsk_12", 0, false},
		{"", 0, false},
	} {
		got, ok := ParseTaskNumber(tc.in)
		if got != tc.want || ok != tc.ok {
			t.Errorf("ParseTaskNumber(%q) = (%d, %v), want (%d, %v)", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}
