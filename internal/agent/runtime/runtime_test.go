package runtime

import (
	"strings"
	"testing"

	"github.com/austiecodes/solax/internal/agent"
	"github.com/austiecodes/solax/pkg/protocol"
)

func TestAllClaudeCompatible(t *testing.T) {
	ds, err := All("", "mycc", "/opt/tools/other-cc")
	if err != nil {
		t.Fatal(err)
	}
	var kinds []protocol.Kind
	for _, d := range ds {
		kinds = append(kinds, d.Kind())
	}
	want := []protocol.Kind{protocol.KindPi, protocol.KindCodex, protocol.KindClaude, protocol.KindAgy, "mycc", "other-cc"}
	if len(kinds) != len(want) {
		t.Fatalf("kinds = %v, want %v", kinds, want)
	}
	for i := range want {
		if kinds[i] != want[i] {
			t.Fatalf("kinds = %v, want %v", kinds, want)
		}
	}
	for _, bad := range [][]string{{"My CC"}, {"/x/codex"}, {"pi"}, {"/x/agy"}, {"mycc", "/y/mycc"}} {
		if _, err := All("", bad...); err == nil {
			t.Errorf("All(%q) has no error", bad)
		}
	}
}

func TestAllBuiltinBinary(t *testing.T) {
	ds, err := All("", "/opt/real/claude")
	if err != nil {
		t.Fatal(err)
	}
	if n := len(ds); n != len(protocol.BuiltinKinds) {
		t.Fatalf("%d runtimes, want the %d built-ins", n, len(protocol.BuiltinKinds))
	}
	d, err := agent.Find(ds, protocol.KindClaude)
	if err != nil {
		t.Fatal(err)
	}
	if fp := d.(interface{ Fingerprint() string }).Fingerprint(); !strings.HasPrefix(fp, "/opt/real/claude:") {
		t.Fatalf("claude fingerprint = %q, want the configured path", fp)
	}
}
