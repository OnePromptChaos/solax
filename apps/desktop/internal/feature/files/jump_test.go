package files

import "testing"

func TestJumpStackBackAndForward(t *testing.T) {
	js := NewJumpStack()
	changes := 0
	js.OnChange = func() { changes++ }

	if js.CanBack() || js.CanForward() {
		t.Fatal("new jump stack must be empty")
	}
	if _, ok := js.Back(JumpLocation{MachineID: "m1", Path: "/a.go", Line: 1}); ok {
		t.Fatal("Back on empty stack must return false")
	}
	if _, ok := js.Forward(JumpLocation{MachineID: "m1", Path: "/a.go", Line: 1}); ok {
		t.Fatal("Forward on empty stack must return false")
	}
	if changes != 0 {
		t.Fatalf("empty navigation triggered %d OnChange calls", changes)
	}

	locA := JumpLocation{MachineID: "m1", Path: "/repo/a.go", Line: 10, Col: 2}
	locB := JumpLocation{MachineID: "m1", Path: "/repo/b.go", Line: 25, Col: 4, InPanel: true}
	locC := JumpLocation{MachineID: "m1", Path: "/repo/c.go", Line: 40, Col: 1}

	js.Push(locA)
	js.Push(locB)
	if !js.CanBack() || js.CanForward() {
		t.Fatalf("state after pushes: back=%v forward=%v", js.CanBack(), js.CanForward())
	}

	got, ok := js.Back(locC)
	if !ok || got != locB {
		t.Fatalf("first Back = (%+v, %v), want (%+v, true)", got, ok, locB)
	}
	if !js.CanBack() || !js.CanForward() {
		t.Fatalf("state after first Back: back=%v forward=%v", js.CanBack(), js.CanForward())
	}

	got, ok = js.Back(locB)
	if !ok || got != locA {
		t.Fatalf("second Back = (%+v, %v), want (%+v, true)", got, ok, locA)
	}
	if js.CanBack() || !js.CanForward() {
		t.Fatalf("state after second Back: back=%v forward=%v", js.CanBack(), js.CanForward())
	}

	if _, ok := js.Back(locA); ok {
		t.Fatal("third Back must return false")
	}

	got, ok = js.Forward(locA)
	if !ok || got != locB {
		t.Fatalf("first Forward = (%+v, %v), want (%+v, true)", got, ok, locB)
	}

	got, ok = js.Forward(locB)
	if !ok || got != locC {
		t.Fatalf("second Forward = (%+v, %v), want (%+v, true)", got, ok, locC)
	}
	if !js.CanBack() || js.CanForward() {
		t.Fatalf("state after second Forward: back=%v forward=%v", js.CanBack(), js.CanForward())
	}
	if changes != 6 {
		t.Fatalf("OnChange calls = %d, want 6", changes)
	}
}

func TestJumpStackPushTruncatesForwardAndDeduplicates(t *testing.T) {
	js := NewJumpStack()
	locA := JumpLocation{MachineID: "m1", Path: "/a.go", Line: 10, Col: 1}
	locB := JumpLocation{MachineID: "m1", Path: "/b.go", Line: 20, Col: 1}
	locC := JumpLocation{MachineID: "m1", Path: "/c.go", Line: 30, Col: 1}

	// Empty machine or path entries are ignored.
	js.Push(JumpLocation{})
	js.Push(JumpLocation{MachineID: "m1"})
	js.Push(JumpLocation{Path: "/a.go"})
	if js.CanBack() {
		t.Fatal("invalid entries were pushed")
	}

	// Consecutive identical (MachineID, Path, Line) entries are deduplicated.
	js.Push(locA)
	js.Push(JumpLocation{MachineID: "m1", Path: "/a.go", Line: 10, Col: 9})
	js.Push(locB)

	// Back once to populate forward stack, then Push truncates forward.
	if got, ok := js.Back(locC); !ok || got != locB {
		t.Fatalf("Back = (%+v, %v), want locB", got, ok)
	}
	if !js.CanForward() {
		t.Fatal("expected forward entry after Back")
	}

	js.Push(JumpLocation{MachineID: "m1", Path: "/d.go", Line: 5, Col: 3})
	if js.CanForward() {
		t.Fatal("Push did not truncate forward history")
	}

	// Only /d.go and deduplicated /a.go remain in back history.
	if got, ok := js.Back(locC); !ok || got.Path != "/d.go" {
		t.Fatalf("Back 1 = (%+v, %v), want /d.go", got, ok)
	}
	if got, ok := js.Back(locC); !ok || got.Path != "/a.go" || got.Line != 10 {
		t.Fatalf("Back 2 = (%+v, %v), want /a.go:10", got, ok)
	}
	if _, ok := js.Back(locC); ok {
		t.Fatal("duplicate /a.go:10 entry was not deduplicated")
	}

	// Forward deduplicates identical cur values pushed by Back.
	if got, ok := js.Forward(locA); !ok || got != locC {
		t.Fatalf("Forward = (%+v, %v), want locC", got, ok)
	}
	if js.CanForward() {
		t.Fatal("duplicate cur values were not deduplicated in forward stack")
	}
}

func TestJumpStackCapAndClear(t *testing.T) {
	js := NewJumpStack()
	for i := 1; i <= 150; i++ {
		js.Push(JumpLocation{MachineID: "m1", Path: "/a.go", Line: i, Col: 1})
	}

	var popped []int
	cur := JumpLocation{MachineID: "m1", Path: "/end.go", Line: 1}
	for {
		loc, ok := js.Back(cur)
		if !ok {
			break
		}
		popped = append(popped, loc.Line)
		cur = loc
	}
	if len(popped) != maxJumpHistory {
		t.Fatalf("popped %d entries, want %d", len(popped), maxJumpHistory)
	}
	if popped[0] != 150 || popped[len(popped)-1] != 51 {
		t.Fatalf("range = [%d .. %d], want [150 .. 51]", popped[0], popped[len(popped)-1])
	}

	changes := 0
	js.OnChange = func() { changes++ }
	js.Clear()
	if js.CanBack() || js.CanForward() {
		t.Fatal("Clear left entries in stack")
	}
	if changes != 1 {
		t.Fatalf("Clear OnChange calls = %d, want 1", changes)
	}
	// Clearing an already empty stack is a no-op.
	js.Clear()
	if changes != 1 {
		t.Fatalf("second Clear OnChange calls = %d, want 1", changes)
	}
}

func TestJumpStackBackWithInvalidCur(t *testing.T) {
	js := NewJumpStack()
	loc := JumpLocation{MachineID: "m1", Path: "/a.go", Line: 7, Col: 2}
	js.Push(loc)

	got, ok := js.Back(JumpLocation{})
	if !ok || got != loc {
		t.Fatalf("Back with invalid cur = (%+v, %v), want (%+v, true)", got, ok, loc)
	}
	if js.CanForward() {
		t.Fatal("invalid cur was pushed to forward stack")
	}
}
