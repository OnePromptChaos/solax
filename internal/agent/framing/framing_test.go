package framing

import (
	"io"
	"strings"
	"testing"
)

func TestReaderSplitsOnLFOnly(t *testing.T) {
	in := "{\"a\":\"x y\"}\r\n\n{\"b\":1}\n{\"c\":2}"
	r := NewReader(strings.NewReader(in))
	want := []string{"{\"a\":\"x y\"}", `{"b":1}`, `{"c":2}`}
	for i, w := range want {
		got, err := r.Next()
		if err != nil || string(got) != w {
			t.Fatalf("record %d = %q, %v; want %q", i, got, err, w)
		}
	}
	if _, err := r.Next(); err != io.EOF {
		t.Fatalf("after last record: %v, want EOF", err)
	}
}

func TestReaderLongRecord(t *testing.T) {
	long := `{"x":"` + strings.Repeat("a", 200<<10) + `"}`
	got, err := NewReader(strings.NewReader(long + "\n")).Next()
	if err != nil || string(got) != long {
		t.Fatalf("len = %d, err = %v", len(got), err)
	}
}
