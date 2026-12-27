package router_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/austiecodes/solax/internal/auth"
	"github.com/austiecodes/solax/internal/daemon"
	"github.com/austiecodes/solax/internal/daemonrpc"
	"github.com/austiecodes/solax/internal/server"
	"github.com/austiecodes/solax/internal/server/model"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/acprpc"
	"github.com/austiecodes/solax/pkg/client"
	"github.com/austiecodes/solax/pkg/protocol"
)

func TestMachineWorkspaceFilesRoute(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx := context.Background()
	store, err := model.Open(ctx, filepath.Join(t.TempDir(), "solax.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	app := server.New(store, []byte("secret"), nil)
	defer app.Close()
	srv := httptest.NewServer(app.Handler)
	defer srv.Close()

	owner, err := app.Service.InitOwner(ctx)
	if err != nil {
		t.Fatal(err)
	}
	token, _, err := app.Auth.CreateClient(ctx, "", "test")
	if err != nil {
		t.Fatal(err)
	}
	c := client.New(srv.URL, token)

	machineToken, _ := auth.NewToken(auth.PrefixMachine)
	reg, err := c.RegisterMachine(ctx, protocol.MachineEnrollment{Name: "mac", TokenHash: auth.Hash(machineToken)})
	if err != nil {
		t.Fatal(err)
	}
	pendingToken, _ := auth.NewToken(auth.PrefixMachine)
	pending, err := client.New(srv.URL, "").EnrollMachine(ctx, protocol.MachineEnrollment{Name: "pending", TokenHash: auth.Hash(pendingToken)})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := c.MachineWorkspaceFiles(ctx, reg.MachineID, protocol.WorkspaceFilesRequest{Path: "~/proj"}); status(t, err) != http.StatusServiceUnavailable {
		t.Fatalf("offline status = %v, want 503", err)
	}

	homeDir := t.TempDir()
	projDir := filepath.Join(homeDir, "proj")
	for rel, body := range map[string]string{
		"README.md":           "# Project\n",
		"src/main.go":         "package main\n",
		"src/helper/util.go":  "package helper\n",
		"node_modules/a/b.js": "ignored\n",
	} {
		full := filepath.Join(projDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	canonProj, err := filepath.EvalSymlinks(projDir)
	if err != nil {
		t.Fatal(err)
	}

	d := &daemon.Daemon{}
	connectDaemon(t, srv.URL, app, reg.MachineID, machineToken, protocol.MachineInfo{
		MachineID: reg.MachineID,
		Home:      homeDir,
	}, func(ctx context.Context, msg acprpc.Message, notify func(acp.UpdateSessionNotification) error) (any, *acprpc.Error) {
		switch msg.Method {
		case acp.AgentMethodsSessionList:
			return acp.ListSessionsResponse{}, nil
		case daemonrpc.ListWorkspaceFiles:
			return d.HandleRPC(ctx, msg, notify)
		default:
			return nil, &acprpc.Error{Code: acp.ErrorCodeMethodNotFound, Message: "Unknown method"}
		}
	})

	got, err := c.MachineWorkspaceFiles(ctx, reg.MachineID, protocol.WorkspaceFilesRequest{
		Path:        "~/proj/",
		IncludeDirs: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.Root != canonProj || got.Truncated {
		t.Fatalf("result = %+v, want root %q", got, canonProj)
	}
	wantEntries := []protocol.WorkspaceFileEntry{
		{Path: "README.md"},
		{Path: "src", IsDirectory: true},
		{Path: "src/helper", IsDirectory: true},
		{Path: "src/main.go"},
		{Path: "src/helper/util.go"},
	}
	if !slices.Equal(got.Entries, wantEntries) {
		t.Fatalf("entries = %+v\nwant    = %+v", got.Entries, wantEntries)
	}

	queried, err := c.MachineWorkspaceFiles(ctx, reg.MachineID, protocol.WorkspaceFilesRequest{
		Path:  "~/proj",
		Query: "main",
		Limit: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(queried.Entries) != 1 || queried.Entries[0].Path != "src/main.go" || queried.Truncated {
		t.Fatalf("queried = %+v", queried)
	}

	if _, err := c.MachineWorkspaceFiles(ctx, pending.MachineID, protocol.WorkspaceFilesRequest{Path: "~/proj"}); status(t, err) != http.StatusForbidden {
		t.Fatalf("pending status = %v, want 403", err)
	}
	if _, err := c.MachineWorkspaceFiles(ctx, reg.MachineID, protocol.WorkspaceFilesRequest{Path: "relative"}); status(t, err) != http.StatusBadRequest {
		t.Fatalf("relative path status = %v, want 400", err)
	}
	if _, err := c.MachineWorkspaceFiles(ctx, reg.MachineID, protocol.WorkspaceFilesRequest{Path: "~/missing"}); status(t, err) != http.StatusNotFound {
		t.Fatalf("missing path status = %v, want 404", err)
	}

	agentToken, err := app.Auth.IssueToken(ctx, model.TokenRequest{OwnerID: owner.ID, Subject: "bot_1", Task: "tsk_1"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.New(srv.URL, agentToken).MachineWorkspaceFiles(ctx, reg.MachineID, protocol.WorkspaceFilesRequest{Path: "~/proj"}); status(t, err) != http.StatusForbidden {
		t.Fatalf("agent token status = %v, want 403", err)
	}
}
