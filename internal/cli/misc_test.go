package cli

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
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
	srv := httptest.NewServer(mux)
	defer srv.Close()
	t.Setenv(EnvServer, srv.URL)
	t.Setenv(EnvToken, "test")
	for _, kind := range []string{"agent", "machine", "project", "message"} {
		out, err := run(t, "recall", "--"+kind, "123")
		if err != nil || out != "123 ("+kind+")\nFound\n" {
			t.Errorf("recall --%s 123 = %q, %v", kind, out, err)
		}
	}
	out, err := run(t, "--json", "recall", "--agent=agt_123")
	var obj protocol.Object
	if err != nil || json.Unmarshal([]byte(out), &obj) != nil || obj.Type != "agent" || obj.ID != "agt_123" {
		t.Fatalf("recall JSON = %q, %v", out, err)
	}
}

func TestRecallRequiresOneTypeAndID(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("invalid input reached the server")
	}))
	defer srv.Close()
	t.Setenv(EnvServer, srv.URL)
	t.Setenv(EnvToken, "test")
	for _, args := range [][]string{
		{}, {"agt_123"}, {"--agent"}, {"--agent", " "}, {"--agent", "a", "extra"},
		{"--agent", "a", "--machine", "m"}, {"--unknown", "a"},
	} {
		if _, err := run(t, append([]string{"recall"}, args...)...); err == nil {
			t.Errorf("accepted recall %s", strings.Join(args, " "))
		}
	}
}
