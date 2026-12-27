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

func TestMachineWorkspaceFiles(t *testing.T) {
	ctx := context.Background()
	const token = "sxc_test_token"
	const machineID = "mch/one two"
	const escapedID = "mch%2Fone%20two"

	wantReq := protocol.WorkspaceFilesRequest{
		Path:        "~/codes/solax",
		Query:       "rpc",
		Limit:       50,
		IncludeDirs: true,
	}
	wantRes := protocol.WorkspaceFilesResult{
		Root: "/Users/dev/codes/solax",
		Entries: []protocol.WorkspaceFileEntry{
			{Path: "internal/daemon", IsDirectory: true},
			{Path: "internal/daemon/rpc.go"},
		},
		Truncated: true,
	}

	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("method = %s, want POST", r.Method)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer "+token {
			t.Errorf("Authorization = %q, want Bearer %s", got, token)
		}
		gotPath = r.URL.EscapedPath()
		w.Header().Set("Content-Type", "application/json")
		if gotPath == "/v1/machines/"+escapedID+"/files" {
			var req protocol.WorkspaceFilesRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Errorf("decode request: %v", err)
			}
			if !reflect.DeepEqual(req, wantReq) {
				t.Errorf("req = %+v, want %+v", req, wantReq)
			}
			_ = json.NewEncoder(w).Encode(wantRes)
			return
		}
		w.WriteHeader(http.StatusServiceUnavailable)
		_ = json.NewEncoder(w).Encode(protocol.ErrorResponse{Error: "machine offline"})
	}))
	defer srv.Close()

	c := client.New(srv.URL, token)
	got, err := c.MachineWorkspaceFiles(ctx, machineID, wantReq)
	if err != nil || !reflect.DeepEqual(got, wantRes) {
		t.Fatalf("MachineWorkspaceFiles = %+v, %v; want %+v", got, err, wantRes)
	}
	if gotPath != "/v1/machines/"+escapedID+"/files" {
		t.Fatalf("path = %q", gotPath)
	}

	_, err = c.MachineWorkspaceFiles(ctx, "offline", wantReq)
	var ce *client.Error
	if !errors.As(err, &ce) || ce.Status != http.StatusServiceUnavailable || ce.Message != "machine offline" {
		t.Fatalf("offline error = %v, want 503 machine offline", err)
	}
}
