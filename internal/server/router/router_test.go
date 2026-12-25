package router_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/austiecodes/solax/internal/auth"
	"github.com/austiecodes/solax/internal/errs"
	"github.com/austiecodes/solax/internal/server/desktop"
	"github.com/austiecodes/solax/internal/server/model"
	"github.com/austiecodes/solax/internal/server/router"
	"github.com/austiecodes/solax/internal/server/service"
	"github.com/austiecodes/solax/pkg/client"
	"github.com/austiecodes/solax/pkg/protocol"
)

func status(t *testing.T, err error) int {
	t.Helper()
	var ce *client.Error
	if !errors.As(err, &ce) {
		t.Fatalf("want a server error, got %v", err)
	}
	return ce.Status
}

func TestTopologyOverHTTP(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx := context.Background()
	if err := model.Open(ctx, filepath.Join(t.TempDir(), "solax.db")); err != nil {
		t.Fatal(err)
	}
	defer model.Close()
	auth.SetSecret([]byte("secret"))
	srv := httptest.NewServer(router.New(http.NotFoundHandler(), desktop.New()))
	defer srv.Close()

	owner, err := service.InitOwner(ctx)
	if err != nil {
		t.Fatal(err)
	}
	token, _, err := auth.CreateClient(ctx, "", "test")
	if err != nil {
		t.Fatal(err)
	}
	c := client.New(srv.URL, token)
	if err := c.Ping(ctx); err != nil {
		t.Fatal(err)
	}
	if code := status(t, client.New(srv.URL, "sxc_wrong").Ping(ctx)); code != http.StatusUnauthorized {
		t.Fatalf("bad token = %d", code)
	}

	machineToken, _ := auth.NewToken(auth.PrefixMachine)
	reg, err := c.RegisterMachine(ctx, protocol.MachineEnrollment{Name: "mac", TokenHash: auth.Hash(machineToken)})
	if err != nil || reg.State != protocol.MachineApproved {
		t.Fatalf("register = %+v, %v", reg, err)
	}
	cl, err := auth.Verify(ctx, machineToken)
	if err != nil || cl.Kind != auth.KindMachine || cl.Subject != reg.MachineID {
		t.Fatalf("machine claims = %+v, %v", cl, err)
	}
	if code := status(t, client.New(srv.URL, machineToken).Ping(ctx)); code != http.StatusForbidden {
		t.Fatalf("machine token on REST = %d", code)
	}

	otherToken, _ := auth.NewToken(auth.PrefixMachine)
	enr, err := client.New(srv.URL, "").EnrollMachine(ctx, protocol.MachineEnrollment{Name: "pi", TokenHash: auth.Hash(otherToken)})
	if err != nil || enr.State != protocol.MachinePending || enr.PairCode == "" {
		t.Fatalf("enroll = %+v, %v", enr, err)
	}
	if _, err := auth.Verify(ctx, otherToken); !errors.Is(err, errs.ErrForbidden) {
		t.Fatalf("pending machine verify = %v", err)
	}
	if _, err := c.ApproveMachine(ctx, enr.PairCode); err != nil {
		t.Fatal(err)
	}

	if err := service.MachineConnected(ctx, reg.MachineID, protocol.MachineInfo{Runtimes: []protocol.RuntimeProbe{
		{Kind: protocol.KindClaude, OK: true}, {Kind: protocol.KindCodex, OK: true}}}); err != nil {
		t.Fatal(err)
	}
	previousDirectories := service.ListDirectories
	previousReadFile := service.ReadFile
	previousGitStatus := service.GitStatus
	previousGitDiff := service.GitDiff
	service.ListDirectories = func(context.Context, string, protocol.DirectoryRequest) (protocol.DirectoryList, error) {
		return protocol.DirectoryList{Entries: []protocol.DirectoryEntry{{Name: "solax", IsDirectory: true}, {Name: "orca", IsDirectory: true}}}, nil
	}
	service.ReadFile = func(context.Context, string, protocol.FileReadRequest) (protocol.FileReadResult, error) {
		return protocol.FileReadResult{AbsolutePath: "/home/user/README.md", Kind: "text", Content: "hello", NextOffset: 0}, nil
	}
	service.GitStatus = func(context.Context, string, protocol.GitStatusRequest) (protocol.GitStatusResult, error) {
		return protocol.GitStatusResult{IsRepo: true, Root: "/home/user/codes/solax", Branch: "main", Changes: []protocol.GitFileChange{{Path: "README.md", Status: "M", Additions: 2, Deletions: 1}}}, nil
	}
	service.GitDiff = func(context.Context, string, protocol.GitDiffRequest) (protocol.GitDiffResult, error) {
		return protocol.GitDiffResult{Root: "/home/user/codes/solax", File: "README.md", Additions: 2, Deletions: 1, Diff: "@@ -1 +1,2 @@\n-old\n+new\n+more\n"}, nil
	}
	defer func() {
		service.ListDirectories = previousDirectories
		service.ReadFile = previousReadFile
		service.GitStatus = previousGitStatus
		service.GitDiff = previousGitDiff
	}()
	if dirs, err := c.MachineDirectories(ctx, reg.MachineID, protocol.DirectoryRequest{Path: "~/codes"}); err != nil || len(dirs.Entries) != 2 || dirs.Entries[0].Name != "solax" || dirs.Entries[1].Name != "orca" {
		t.Fatalf("machine directories = %+v, %v", dirs, err)
	}
	if file, err := c.MachineFile(ctx, reg.MachineID, protocol.FileReadRequest{Path: "~/README.md", Length: 512}); err != nil || file.Content != "hello" || file.Kind != "text" {
		t.Fatalf("machine file = %+v, %v", file, err)
	}
	if st, err := c.MachineGitStatus(ctx, reg.MachineID, protocol.GitStatusRequest{Path: "~/codes/solax"}); err != nil || !st.IsRepo || st.Branch != "main" || len(st.Changes) != 1 {
		t.Fatalf("machine git status = %+v, %v", st, err)
	}
	if diff, err := c.MachineGitDiff(ctx, reg.MachineID, protocol.GitDiffRequest{Path: "~/codes/solax", File: "README.md"}); err != nil || diff.Additions != 2 || diff.Deletions != 1 {
		t.Fatalf("machine git diff = %+v, %v", diff, err)
	}
	service.ReadFile = func(context.Context, string, protocol.FileReadRequest) (protocol.FileReadResult, error) {
		return protocol.FileReadResult{}, errs.ErrForbidden
	}
	if _, err := c.MachineFile(ctx, reg.MachineID, protocol.FileReadRequest{Path: "~/secret"}); status(t, err) != http.StatusForbidden {
		t.Fatalf("permission error = %v", err)
	}
	for _, a := range []protocol.CreateBotRequest{
		{Machine: "mac", Name: "backend", Runtime: protocol.KindClaude, Description: "Go backend"},
		{Machine: reg.MachineID, Name: "infra", Runtime: protocol.KindCodex},
	} {
		if _, err := c.CreateBot(ctx, a); err != nil {
			t.Fatalf("create bot %s: %v", a.Name, err)
		}
	}
	const name = "/Go + 审查/🦀 ?#%2F"
	created, err := c.CreateBot(ctx, protocol.CreateBotRequest{Machine: reg.MachineID, Name: name, Runtime: protocol.KindCodex})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := c.UpdateBot(ctx, name, protocol.UpdateBotRequest{}); err != nil || got.ID != created.ID {
		t.Fatalf("update %q: %+v, %v", name, got, err)
	}
	if err := c.DeleteBot(ctx, name); err != nil {
		t.Fatal(err)
	}
	machines, err := c.Machines(ctx)
	if err != nil || len(machines) != 2 {
		t.Fatalf("machines = %+v, %v", machines, err)
	}
	bots, err := c.Bots(ctx)
	if err != nil || len(bots) != 2 || !bots[0].Online || bots[0].Machine != "mac" {
		t.Fatalf("bots = %+v, %v", bots, err)
	}

	obj, err := c.Recall(ctx, "bot", bots[0].ID)
	if err != nil || obj.Type != "bot" || obj.Links["machine"] != reg.MachineID {
		t.Fatalf("recall = %+v, %v", obj, err)
	}
	if _, err := c.Recall(ctx, "machine", bots[0].ID); status(t, err) != http.StatusNotFound {
		t.Fatalf("wrong object type: %v", err)
	}
	if _, err := c.Recall(ctx, "unknown", bots[0].ID); status(t, err) != http.StatusBadRequest {
		t.Fatalf("unsupported object type: %v", err)
	}

	agentToken, err := auth.IssueToken(ctx, model.TokenRequest{OwnerID: owner.ID, Subject: bots[0].ID, Task: "tsk_1"})
	if err != nil {
		t.Fatal(err)
	}
	worker := client.New(srv.URL, agentToken)
	if ags, err := worker.Bots(ctx); err != nil || len(ags) != 2 {
		t.Fatalf("worker bots = %+v, %v", ags, err)
	}
	if _, err := worker.Dispatch(ctx, protocol.DispatchRequest{Bot: "infra", Prompt: "x"}); status(t, err) != http.StatusForbidden {
		t.Fatalf("worker dispatch: %v", err)
	}
	if _, err := worker.Tasks(ctx, 0); status(t, err) != http.StatusForbidden {
		t.Fatalf("worker tasks: %v", err)
	}
	if _, err := worker.CreateBot(ctx, protocol.CreateBotRequest{Machine: "mac", Name: "w2", Runtime: protocol.KindClaude}); status(t, err) != http.StatusForbidden {
		t.Fatalf("worker creates a bot: %v", err)
	}

	if _, err := worker.UpdateBot(ctx, "backend", protocol.UpdateBotRequest{Description: new("changed")}); status(t, err) != http.StatusForbidden {
		t.Fatalf("worker edits a bot: %v", err)
	}
	if err := worker.DeleteBot(ctx, "backend"); status(t, err) != http.StatusForbidden {
		t.Fatalf("worker removes a bot: %v", err)
	}

	res, err := http.Post(srv.URL+"/v1/machines/enroll", "application/json", strings.NewReader("{"))
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusBadRequest {
		t.Fatalf("bad body = %d", res.StatusCode)
	}

	if err := c.RevokeMachine(ctx, reg.MachineID); err != nil {
		t.Fatal(err)
	}
	if _, err := auth.Verify(ctx, machineToken); !errors.Is(err, errs.ErrForbidden) {
		t.Fatalf("revoked machine verify = %v", err)
	}

	list, err := auth.ListClients(ctx, "")
	if err != nil || len(list) != 1 || list[0].LastUsed.IsZero() {
		t.Fatalf("clients = %+v, %v", list, err)
	}
	if err := auth.RevokeClient(ctx, list[0].ID); err != nil {
		t.Fatal(err)
	}
	if code := status(t, c.Ping(ctx)); code != http.StatusUnauthorized {
		t.Fatalf("revoked client = %d", code)
	}
}
