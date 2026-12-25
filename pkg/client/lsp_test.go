package client_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/austiecodes/solax/pkg/client"
	"github.com/austiecodes/solax/pkg/protocol"
)

func TestMachineLSPEndpoints(t *testing.T) {
	ctx := context.Background()
	const token = "sxc_test_token"
	const machineID = "mch/one two"
	const escapedID = "mch%2Fone%20two"

	wantLocs := protocol.LSPLocationsResult{
		Available: true,
		Language:  "go",
		Server:    "gopls",
		Locations: []protocol.LSPLocation{
			{
				Path: "/repo/main.go",
				Range: protocol.LSPRange{
					Start: protocol.LSPPosition{Line: 10, Character: 4},
					End:   protocol.LSPPosition{Line: 10, Character: 12},
				},
				Preview: "func main() {",
			},
		},
	}
	wantHover := protocol.LSPHoverResult{
		Available: true,
		Language:  "go",
		Server:    "gopls",
		Markdown:  "```go\nfunc main()\n```",
		Range: &protocol.LSPRange{
			Start: protocol.LSPPosition{Line: 10, Character: 5},
			End:   protocol.LSPPosition{Line: 10, Character: 9},
		},
	}
	wantSymbols := protocol.LSPSymbolsResult{
		Available: true,
		Language:  "go",
		Server:    "gopls",
		Symbols: []protocol.LSPDocumentSymbol{
			{
				Name:   "Server",
				Detail: "struct",
				Kind:   23,
				Range: protocol.LSPRange{
					Start: protocol.LSPPosition{Line: 1, Character: 0},
					End:   protocol.LSPPosition{Line: 5, Character: 1},
				},
				SelectionRange: protocol.LSPRange{
					Start: protocol.LSPPosition{Line: 1, Character: 5},
					End:   protocol.LSPPosition{Line: 1, Character: 11},
				},
				Children: []protocol.LSPDocumentSymbol{
					{
						Name: "Addr",
						Kind: 8,
						Range: protocol.LSPRange{
							Start: protocol.LSPPosition{Line: 2, Character: 1},
							End:   protocol.LSPPosition{Line: 2, Character: 12},
						},
						SelectionRange: protocol.LSPRange{
							Start: protocol.LSPPosition{Line: 2, Character: 1},
							End:   protocol.LSPPosition{Line: 2, Character: 5},
						},
					},
				},
			},
		},
	}
	wantDiags := protocol.LSPDiagnosticsResult{
		Available: true,
		Language:  "go",
		Server:    "gopls",
		Diagnostics: []protocol.LSPDiagnostic{
			{
				Range: protocol.LSPRange{
					Start: protocol.LSPPosition{Line: 3, Character: 2},
					End:   protocol.LSPPosition{Line: 3, Character: 7},
				},
				Severity: 1,
				Code:     "UndeclaredName",
				Source:   "compiler",
				Message:  "undefined: foo",
			},
		},
	}

	posReq := protocol.LSPPositionRequest{
		Path:               "/repo/main.go",
		Line:               10,
		Character:          6,
		IncludeDeclaration: true,
	}
	docReq := protocol.LSPDocumentRequest{Path: "/repo/main.go"}

	var gotPaths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method = %s, want POST", r.Method)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer "+token {
			t.Errorf("Authorization = %q, want Bearer %s", got, token)
		}
		if got := r.Header.Get("Content-Type"); got != "application/json" {
			t.Errorf("Content-Type = %q, want application/json", got)
		}
		gotPaths = append(gotPaths, r.URL.EscapedPath())

		w.Header().Set("Content-Type", "application/json")
		switch r.URL.EscapedPath() {
		case "/v1/machines/" + escapedID + "/lsp/definition",
			"/v1/machines/" + escapedID + "/lsp/references",
			"/v1/machines/" + escapedID + "/lsp/implementation":
			var req protocol.LSPPositionRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Errorf("decode position request: %v", err)
			}
			if !reflect.DeepEqual(req, posReq) {
				t.Errorf("position req = %+v, want %+v", req, posReq)
			}
			_ = json.NewEncoder(w).Encode(wantLocs)
		case "/v1/machines/" + escapedID + "/lsp/hover":
			var req protocol.LSPPositionRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Errorf("decode hover request: %v", err)
			}
			if !reflect.DeepEqual(req, posReq) {
				t.Errorf("hover req = %+v, want %+v", req, posReq)
			}
			_ = json.NewEncoder(w).Encode(wantHover)
		case "/v1/machines/" + escapedID + "/lsp/symbols":
			var req protocol.LSPDocumentRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Errorf("decode symbols request: %v", err)
			}
			if !reflect.DeepEqual(req, docReq) {
				t.Errorf("symbols req = %+v, want %+v", req, docReq)
			}
			_ = json.NewEncoder(w).Encode(wantSymbols)
		case "/v1/machines/" + escapedID + "/lsp/diagnostics":
			var req protocol.LSPDocumentRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Errorf("decode diagnostics request: %v", err)
			}
			if !reflect.DeepEqual(req, docReq) {
				t.Errorf("diagnostics req = %+v, want %+v", req, docReq)
			}
			_ = json.NewEncoder(w).Encode(wantDiags)
		default:
			w.WriteHeader(http.StatusServiceUnavailable)
			_ = json.NewEncoder(w).Encode(protocol.ErrorResponse{Error: "machine offline"})
		}
	}))
	defer srv.Close()

	c := client.New(srv.URL, token)

	if got, err := c.MachineLSPDefinition(ctx, machineID, posReq); err != nil || !reflect.DeepEqual(got, wantLocs) {
		t.Fatalf("MachineLSPDefinition = %+v, %v; want %+v", got, err, wantLocs)
	}
	if got, err := c.MachineLSPReferences(ctx, machineID, posReq); err != nil || !reflect.DeepEqual(got, wantLocs) {
		t.Fatalf("MachineLSPReferences = %+v, %v; want %+v", got, err, wantLocs)
	}
	if got, err := c.MachineLSPImplementation(ctx, machineID, posReq); err != nil || !reflect.DeepEqual(got, wantLocs) {
		t.Fatalf("MachineLSPImplementation = %+v, %v; want %+v", got, err, wantLocs)
	}
	if got, err := c.MachineLSPHover(ctx, machineID, posReq); err != nil || !reflect.DeepEqual(got, wantHover) {
		t.Fatalf("MachineLSPHover = %+v, %v; want %+v", got, err, wantHover)
	}
	if got, err := c.MachineLSPSymbols(ctx, machineID, docReq); err != nil || !reflect.DeepEqual(got, wantSymbols) {
		t.Fatalf("MachineLSPSymbols = %+v, %v; want %+v", got, err, wantSymbols)
	}
	if got, err := c.MachineLSPDiagnostics(ctx, machineID, docReq); err != nil || !reflect.DeepEqual(got, wantDiags) {
		t.Fatalf("MachineLSPDiagnostics = %+v, %v; want %+v", got, err, wantDiags)
	}

	wantPaths := []string{
		"/v1/machines/" + escapedID + "/lsp/definition",
		"/v1/machines/" + escapedID + "/lsp/references",
		"/v1/machines/" + escapedID + "/lsp/implementation",
		"/v1/machines/" + escapedID + "/lsp/hover",
		"/v1/machines/" + escapedID + "/lsp/symbols",
		"/v1/machines/" + escapedID + "/lsp/diagnostics",
	}
	if !reflect.DeepEqual(gotPaths, wantPaths) {
		t.Fatalf("paths = %v, want %v", gotPaths, wantPaths)
	}

	_, err := c.MachineLSPDefinition(ctx, "offline", posReq)
	var ce *client.Error
	if !errors.As(err, &ce) || ce.Status != http.StatusServiceUnavailable || ce.Message != "machine offline" {
		t.Fatalf("offline error = %v, want 503 machine offline", err)
	}
}
