package theme

import "testing"

func TestThemes(t *testing.T) {
	for _, name := range Names {
		l, ok := looks[name]
		if !ok || l[0].pal.Dark || !l[1].pal.Dark {
			t.Fatalf("theme %q: %+v", name, l)
		}
	}
	if len(Names) != len(looks) {
		t.Fatalf("%d names for %d looks", len(Names), len(looks))
	}
	if looks["paper"][0].pal.Card == looks["petal"][0].pal.Card {
		t.Fatal("paper and petal have one card color")
	}
	if !Valid(Default) || Valid("neon") {
		t.Fatal("Valid does not know the looks")
	}
}
