package cli

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/austiecodes/solax/pkg/protocol"
)

func TestRecallByType(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/objects/{type}/{id}", func(w http.ResponseWriter, r *http.Request) {
		obj := protocol.Object{Type: r.PathValue("type"), ID: r.PathValue("id"), Summary: "Found"}
		_ = json.NewEncoder(w).Encode(obj)
	})
	useTestServer(t, mux, "test")
	for _, kind := range []string{"bot", "machine", "project", "message"} {
		out, err := run(t, "recall", "--"+kind, "123")
		if err != nil || out != "123 ("+kind+")\nFound\n" {
			t.Errorf("recall --%s 123 = %q, %v", kind, out, err)
		}
	}
	out, err := run(t, "--json", "recall", "--bot=bot_123")
	var obj protocol.Object
	if err != nil || json.Unmarshal([]byte(out), &obj) != nil || obj.Type != "bot" || obj.ID != "bot_123" {
		t.Fatalf("recall JSON = %q, %v", out, err)
	}
}

func TestRecallRequiresOneTypeAndID(t *testing.T) {
	useTestServer(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("invalid input reached the server")
	}), "test")
	for _, args := range [][]string{
		{}, {"bot_123"}, {"--bot"}, {"--bot", " "}, {"--bot", "a", "extra"},
		{"--bot", "a", "--machine", "m"}, {"--unknown", "a"},
	} {
		if _, err := run(t, append([]string{"recall"}, args...)...); err == nil {
			t.Errorf("accepted recall %s", strings.Join(args, " "))
		}
	}
}
