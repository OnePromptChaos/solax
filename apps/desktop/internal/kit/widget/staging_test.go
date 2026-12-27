package widget

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/austiecodes/solax/pkg/protocol"
)

func TestPendingTrayImageLabels(t *testing.T) {
	inputs := []protocol.PendingInput{
		{ID: "in_1", Mode: protocol.ModeFollowUp, State: protocol.InputQueued, Text: "", ImageCount: 1},
		{ID: "in_2", Mode: protocol.ModeSteer, State: protocol.InputSteering, Text: "   \n ", ImageCount: 3},
		{ID: "in_3", Mode: protocol.ModeFollowUp, State: protocol.InputQueued, Text: "compare screenshots", ImageCount: 2},
	}
	spec := PendingSpec{
		Inputs: func() []protocol.PendingInput { return inputs },
	}
	tt := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() { PendingTray(spec) })
	}, 800, 300)

	for _, want := range []string{"[image]", "[3 images]", "compare screenshots", "[2 images]"} {
		if !tt.HasText(want) {
			t.Fatalf("PendingTray missing %q: %q", want, tt.Texts())
		}
	}
	checkClean(t, tt)
}
