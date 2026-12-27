package protocol

import "testing"

func TestRuntimeAndEnvValidation(t *testing.T) {
	for _, good := range []string{"pi", "codex", "claude", "agy", "my-cc-2"} {
		if !ValidRuntimeName(good) {
			t.Errorf("ValidRuntimeName(%q) = false", good)
		}
	}
	for _, bad := range []string{"", "BAD", "1abc", "a_b", "a/b", "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"} {
		if ValidRuntimeName(bad) {
			t.Errorf("ValidRuntimeName(%q) = true", bad)
		}
	}
	for _, good := range []string{"HTTPS_PROXY", "NO_PROXY", "MY_VAR_1"} {
		if !ValidEnvKey(good) {
			t.Errorf("ValidEnvKey(%q) = false", good)
		}
	}
	for _, bad := range []string{"", "A=B", "A B", "A\tB", "A\nB", "A\x00B"} {
		if ValidEnvKey(bad) {
			t.Errorf("ValidEnvKey(%q) = true", bad)
		}
	}
	if !ValidEnvValue("") || !ValidEnvValue("http://127.0.0.1:7890") {
		t.Error("ValidEnvValue rejected valid value")
	}
	if ValidEnvValue("a\x00b") {
		t.Error("ValidEnvValue accepted NUL byte")
	}
	for _, lv := range KindAgy.EffortLevels() {
		if lv == "minimal" {
			t.Fatalf("KindAgy.EffortLevels() = %v, must not include minimal", KindAgy.EffortLevels())
		}
	}
}
