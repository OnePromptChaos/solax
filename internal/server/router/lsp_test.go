package router_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/austiecodes/solax/internal/auth"
	"github.com/austiecodes/solax/internal/daemon/conn"
	"github.com/austiecodes/solax/internal/daemon/supervisor"
	"github.com/austiecodes/solax/internal/daemon/workspace"
	"github.com/austiecodes/solax/internal/errs"
	"github.com/austiecodes/solax/internal/server"
	"github.com/austiecodes/solax/internal/server/desktop"
	"github.com/austiecodes/solax/internal/server/model"
	"github.com/austiecodes/solax/internal/server/router"
	"github.com/austiecodes/solax/internal/server/service"
	"github.com/austiecodes/solax/pkg/client"
	"github.com/austiecodes/solax/pkg/protocol"
)

func saveServiceHooks(t *testing.T) {
	t.Helper()
	prevSendInterrupt := service.SendInterrupt
	prevCloseSession := service.CloseSession
	prevSetSessionConfig := service.SetSessionConfig
	prevListDirectories := service.ListDirectories
	prevReadFile := service.ReadFile
	prevGitStatus := service.GitStatus
	prevGitDiff := service.GitDiff
	prevDef := service.LSPDefinition
	prevRef := service.LSPReferences
	prevImpl := service.LSPImplementation
	prevHover := service.LSPHover
	prevSyms := service.LSPSymbols
	prevDiags := service.LSPDiagnostics
	prevOnline := service.Online
	prevDisconnect := service.Disconnect
	prevPublish := service.Publish
	prevIssueToken := service.IssueToken
	prevWake := service.Wake
	prevCheckWorkflow := service.CheckWorkflow
	prevRunWorkflow := service.RunWorkflow
	prevStopWorkflow := service.StopWorkflow
	prevWakeWorkflow := service.WakeWorkflow
	t.Cleanup(func() {
		service.SendInterrupt = prevSendInterrupt
		service.CloseSession = prevCloseSession
		service.SetSessionConfig = prevSetSessionConfig
		service.ListDirectories = prevListDirectories
		service.ReadFile = prevReadFile
		service.GitStatus = prevGitStatus
		service.GitDiff = prevGitDiff
		service.LSPDefinition = prevDef
		service.LSPReferences = prevRef
		service.LSPImplementation = prevImpl
		service.LSPHover = prevHover
		service.LSPSymbols = prevSyms
		service.LSPDiagnostics = prevDiags
		service.Online = prevOnline
		service.Disconnect = prevDisconnect
		service.Publish = prevPublish
		service.IssueToken = prevIssueToken
		service.Wake = prevWake
		service.CheckWorkflow = prevCheckWorkflow
		service.RunWorkflow = prevRunWorkflow
		service.StopWorkflow = prevStopWorkflow
		service.WakeWorkflow = prevWakeWorkflow
	})
}

func TestMachineLSPRoutes(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx := context.Background()
	if err := model.Open(ctx, filepath.Join(t.TempDir(), "solax.db")); err != nil {
		t.Fatal(err)
	}
	defer model.Close()
	auth.SetSecret([]byte("secret"))
	saveServiceHooks(t)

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

	// Offline approved machine returns 503.
	if _, err := c.MachineLSPDefinition(ctx, reg.MachineID, protocol.LSPPositionRequest{Path: "~/repo/main.go", Line: 1, Character: 2}); status(t, err) != http.StatusServiceUnavailable {
		t.Fatalf("offline machine status = %v, want 503", err)
	}

	if err := service.MachineConnected(ctx, reg.MachineID, protocol.MachineInfo{Home: "/Users/dev"}); err != nil {
		t.Fatal(err)
	}

	var gotDefReq, gotRefReq, gotImplReq, gotHoverReq protocol.LSPPositionRequest
	var gotSymReq, gotDiagReq protocol.LSPDocumentRequest

	wantLocs := protocol.LSPLocationsResult{
		Available: true,
		Language:  "go",
		Server:    "gopls",
		Locations: []protocol.LSPLocation{{Path: "/Users/dev/repo/main.go", Range: protocol.LSPRange{Start: protocol.LSPPosition{Line: 1, Character: 0}, End: protocol.LSPPosition{Line: 1, Character: 4}}, Preview: "func main()"}},
	}
	wantHover := protocol.LSPHoverResult{Available: true, Language: "go", Server: "gopls", Markdown: "func main()"}
	wantSyms := protocol.LSPSymbolsResult{Available: true, Language: "go", Server: "gopls", Symbols: []protocol.LSPDocumentSymbol{{Name: "main", Kind: 12}}}
	wantDiags := protocol.LSPDiagnosticsResult{Available: true, Language: "go", Server: "gopls", Diagnostics: []protocol.LSPDiagnostic{{Severity: 1, Message: "boom"}}}

	service.LSPDefinition = func(_ context.Context, _ string, req protocol.LSPPositionRequest) (protocol.LSPLocationsResult, error) {
		gotDefReq = req
		return wantLocs, nil
	}
	service.LSPReferences = func(_ context.Context, _ string, req protocol.LSPPositionRequest) (protocol.LSPLocationsResult, error) {
		gotRefReq = req
		return wantLocs, nil
	}
	service.LSPImplementation = func(_ context.Context, _ string, req protocol.LSPPositionRequest) (protocol.LSPLocationsResult, error) {
		gotImplReq = req
		return wantLocs, nil
	}
	service.LSPHover = func(_ context.Context, _ string, req protocol.LSPPositionRequest) (protocol.LSPHoverResult, error) {
		gotHoverReq = req
		return wantHover, nil
	}
	service.LSPSymbols = func(_ context.Context, _ string, req protocol.LSPDocumentRequest) (protocol.LSPSymbolsResult, error) {
		gotSymReq = req
		return wantSyms, nil
	}
	service.LSPDiagnostics = func(_ context.Context, _ string, req protocol.LSPDocumentRequest) (protocol.LSPDiagnosticsResult, error) {
		gotDiagReq = req
		return wantDiags, nil
	}

	posReq := protocol.LSPPositionRequest{Path: " ~/repo/main.go/ ", Line: 4, Character: 8, IncludeDeclaration: true}
	docReq := protocol.LSPDocumentRequest{Path: " /abs/repo/main.go/ "}

	if got, err := c.MachineLSPDefinition(ctx, reg.MachineID, posReq); err != nil || !reflect.DeepEqual(got, wantLocs) {
		t.Fatalf("definition = %+v, %v", got, err)
	}
	if gotDefReq.Path != "~/repo/main.go" || gotDefReq.Line != 4 || gotDefReq.Character != 8 || !gotDefReq.IncludeDeclaration {
		t.Fatalf("normalized def req = %+v", gotDefReq)
	}
	if got, err := c.MachineLSPReferences(ctx, reg.MachineID, posReq); err != nil || !reflect.DeepEqual(got, wantLocs) || gotRefReq.Path != "~/repo/main.go" {
		t.Fatalf("references = %+v, %v, req=%+v", got, err, gotRefReq)
	}
	if got, err := c.MachineLSPImplementation(ctx, reg.MachineID, posReq); err != nil || !reflect.DeepEqual(got, wantLocs) || gotImplReq.Path != "~/repo/main.go" {
		t.Fatalf("implementation = %+v, %v, req=%+v", got, err, gotImplReq)
	}
	if got, err := c.MachineLSPHover(ctx, reg.MachineID, posReq); err != nil || !reflect.DeepEqual(got, wantHover) || gotHoverReq.Path != "~/repo/main.go" {
		t.Fatalf("hover = %+v, %v, req=%+v", got, err, gotHoverReq)
	}
	if got, err := c.MachineLSPSymbols(ctx, reg.MachineID, docReq); err != nil || !reflect.DeepEqual(got, wantSyms) || gotSymReq.Path != "/abs/repo/main.go" {
		t.Fatalf("symbols = %+v, %v, req=%+v", got, err, gotSymReq)
	}
	if got, err := c.MachineLSPDiagnostics(ctx, reg.MachineID, docReq); err != nil || !reflect.DeepEqual(got, wantDiags) || gotDiagReq.Path != "/abs/repo/main.go" {
		t.Fatalf("diagnostics = %+v, %v, req=%+v", got, err, gotDiagReq)
	}

	// Verify Cache-Control: no-store header on all LSP routes.
	for _, path := range []string{"definition", "references", "implementation", "hover", "symbols", "diagnostics"} {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, srv.URL+"/v1/machines/"+reg.MachineID+"/lsp/"+path, strings.NewReader(`{"path":"~/repo/main.go","line":0,"character":0}`))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s status = %d, want 200", path, resp.StatusCode)
		}
		if cc := resp.Header.Get("Cache-Control"); cc != "no-store" {
			t.Fatalf("%s Cache-Control = %q, want no-store", path, cc)
		}
	}

	// Verify 32 KiB body size limit via MaxBytesReader.
	hugeBody := `{"path":"/` + strings.Repeat("a", 33<<10) + `"}`
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, srv.URL+"/v1/machines/"+reg.MachineID+"/lsp/symbols", strings.NewReader(hugeBody))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("oversized body status = %d, want 400", resp.StatusCode)
	}

	// Auth and machine state checks.
	if _, err := client.New(srv.URL, "sxc_bad").MachineLSPDefinition(ctx, reg.MachineID, posReq); status(t, err) != http.StatusUnauthorized {
		t.Fatalf("bad token status = %v, want 401", err)
	}
	if _, err := client.New(srv.URL, machineToken).MachineLSPDefinition(ctx, reg.MachineID, posReq); status(t, err) != http.StatusForbidden {
		t.Fatalf("machine token status = %v, want 403", err)
	}
	agentToken, err := auth.IssueToken(ctx, model.TokenRequest{OwnerID: owner.ID, Subject: "bot_1", Task: "tsk_1"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.New(srv.URL, agentToken).MachineLSPSymbols(ctx, reg.MachineID, docReq); status(t, err) != http.StatusForbidden {
		t.Fatalf("agent token status = %v, want 403", err)
	}
	if _, err := c.MachineLSPHover(ctx, pending.MachineID, posReq); status(t, err) != http.StatusForbidden {
		t.Fatalf("pending machine status = %v, want 403", err)
	}
	if _, err := c.MachineLSPHover(ctx, "mch_missing", posReq); status(t, err) != http.StatusNotFound {
		t.Fatalf("missing machine status = %v, want 404", err)
	}

	// Validation checks.
	for _, tc := range []struct {
		name string
		call func() error
	}{
		{name: "relative path", call: func() error {
			_, err := c.MachineLSPDefinition(ctx, reg.MachineID, protocol.LSPPositionRequest{Path: "repo/main.go", Line: 0, Character: 0})
			return err
		}},
		{name: "empty path", call: func() error {
			_, err := c.MachineLSPSymbols(ctx, reg.MachineID, protocol.LSPDocumentRequest{Path: ""})
			return err
		}},
		{name: "path over 4096", call: func() error {
			_, err := c.MachineLSPDiagnostics(ctx, reg.MachineID, protocol.LSPDocumentRequest{Path: "/" + strings.Repeat("x", 4096)})
			return err
		}},
		{name: "negative line", call: func() error {
			_, err := c.MachineLSPReferences(ctx, reg.MachineID, protocol.LSPPositionRequest{Path: "/repo/main.go", Line: -1, Character: 0})
			return err
		}},
		{name: "negative character", call: func() error {
			_, err := c.MachineLSPImplementation(ctx, reg.MachineID, protocol.LSPPositionRequest{Path: "/repo/main.go", Line: 0, Character: -1})
			return err
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if code := status(t, tc.call()); code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400", code)
			}
		})
	}

	// Service error status mapping.
	for _, tc := range []struct {
		name string
		err  error
		want int
	}{
		{name: "invalid", err: errs.ErrInvalid, want: http.StatusBadRequest},
		{name: "forbidden", err: errs.ErrForbidden, want: http.StatusForbidden},
		{name: "not found", err: errs.ErrNotFound, want: http.StatusNotFound},
		{name: "unavailable", err: errs.ErrUnavailable, want: http.StatusServiceUnavailable},
	} {
		t.Run("error_"+tc.name, func(t *testing.T) {
			service.LSPHover = func(context.Context, string, protocol.LSPPositionRequest) (protocol.LSPHoverResult, error) {
				return protocol.LSPHoverResult{}, tc.err
			}
			if _, err := c.MachineLSPHover(ctx, reg.MachineID, posReq); status(t, err) != tc.want {
				t.Fatalf("status = %v, want %d", err, tc.want)
			}
		})
	}
}

type stubLSPProvider struct {
	mu      sync.Mutex
	paths   []string
	nextErr error
}

func (p *stubLSPProvider) record(path string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.paths = append(p.paths, path)
	return p.nextErr
}

func (p *stubLSPProvider) setErr(err error) {
	p.mu.Lock()
	p.nextErr = err
	p.mu.Unlock()
}

func (p *stubLSPProvider) Definition(_ context.Context, req protocol.LSPPositionRequest) (protocol.LSPLocationsResult, error) {
	if err := p.record(req.Path); err != nil {
		return protocol.LSPLocationsResult{}, err
	}
	return protocol.LSPLocationsResult{
		Available: true,
		Language:  "go",
		Server:    "gopls",
		Locations: []protocol.LSPLocation{{Path: req.Path, Range: protocol.LSPRange{Start: protocol.LSPPosition{Line: req.Line, Character: req.Character}}}},
	}, nil
}

func (p *stubLSPProvider) References(_ context.Context, req protocol.LSPPositionRequest) (protocol.LSPLocationsResult, error) {
	if err := p.record(req.Path); err != nil {
		return protocol.LSPLocationsResult{}, err
	}
	return protocol.LSPLocationsResult{Available: true, Language: "go", Server: "gopls", Locations: []protocol.LSPLocation{{Path: req.Path}}}, nil
}

func (p *stubLSPProvider) Implementation(_ context.Context, req protocol.LSPPositionRequest) (protocol.LSPLocationsResult, error) {
	if err := p.record(req.Path); err != nil {
		return protocol.LSPLocationsResult{}, err
	}
	return protocol.LSPLocationsResult{Available: true, Language: "go", Server: "gopls", Locations: []protocol.LSPLocation{{Path: req.Path}}}, nil
}

func (p *stubLSPProvider) Hover(_ context.Context, req protocol.LSPPositionRequest) (protocol.LSPHoverResult, error) {
	if err := p.record(req.Path); err != nil {
		return protocol.LSPHoverResult{}, err
	}
	return protocol.LSPHoverResult{Available: true, Language: "go", Server: "gopls", Markdown: req.Path}, nil
}

func (p *stubLSPProvider) DocumentSymbols(_ context.Context, req protocol.LSPDocumentRequest) (protocol.LSPSymbolsResult, error) {
	if err := p.record(req.Path); err != nil {
		return protocol.LSPSymbolsResult{}, err
	}
	return protocol.LSPSymbolsResult{Available: true, Language: "go", Server: "gopls", Symbols: []protocol.LSPDocumentSymbol{{Name: req.Path, Kind: 12}}}, nil
}

func (p *stubLSPProvider) Diagnostics(_ context.Context, req protocol.LSPDocumentRequest) (protocol.LSPDiagnosticsResult, error) {
	if err := p.record(req.Path); err != nil {
		return protocol.LSPDiagnosticsResult{}, err
	}
	return protocol.LSPDiagnosticsResult{Available: true, Language: "go", Server: "gopls", Diagnostics: []protocol.LSPDiagnostic{{Severity: 2, Message: req.Path}}}, nil
}

func TestMachineLSPEndToEndHubAndSupervisor(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := model.Open(ctx, filepath.Join(t.TempDir(), "solax.db")); err != nil {
		t.Fatal(err)
	}
	defer model.Close()
	saveServiceHooks(t)

	app := server.New([]byte("secret-key-for-lsp-test-0123456789"), nil)
	defer app.Close()
	srv := httptest.NewServer(app.Handler)
	defer srv.Close()

	if _, err := service.InitOwner(ctx); err != nil {
		t.Fatal(err)
	}
	token, _, err := auth.CreateClient(ctx, "", "desktop")
	if err != nil {
		t.Fatal(err)
	}
	c := client.New(srv.URL, token)

	machineToken, _ := auth.NewToken(auth.PrefixMachine)
	reg, err := c.RegisterMachine(ctx, protocol.MachineEnrollment{Name: "remote-box", TokenHash: auth.Hash(machineToken)})
	if err != nil {
		t.Fatal(err)
	}

	provider := &stubLSPProvider{}
	sup := supervisor.New(ctx, supervisor.Config{
		LSP:  provider,
		Send: func(context.Context, protocol.Event) error { return nil },
	})
	defer func() { _ = sup.Shutdown(context.Background()) }()

	daemonConn := conn.New(srv.URL, machineToken, func(context.Context) protocol.MachineInfo {
		return protocol.MachineInfo{MachineID: reg.MachineID, Home: "/Users/dev"}
	}, nil)
	daemonCtx, stopDaemon := context.WithCancel(ctx)
	daemonDone := make(chan error, 1)
	go func() {
		daemonDone <- daemonConn.Run(daemonCtx, sup)
	}()
	defer func() {
		stopDaemon()
		<-daemonDone
	}()

	// Wait until the daemon connects and marks the machine online.
	deadline := time.Now().Add(5 * time.Second)
	for {
		ms, err := c.Machines(ctx)
		if err == nil && len(ms) == 1 && ms[0].Online {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("daemon did not come online: %+v, %v", ms, err)
		}
		time.Sleep(20 * time.Millisecond)
	}

	const wantExpanded = "/Users/dev/project/main.go"
	posReq := protocol.LSPPositionRequest{Path: "~/project/main.go", Line: 3, Character: 7, IncludeDeclaration: true}
	docReq := protocol.LSPDocumentRequest{Path: "~/project/main.go"}

	if res, err := c.MachineLSPDefinition(ctx, reg.MachineID, posReq); err != nil || !res.Available || len(res.Locations) != 1 || res.Locations[0].Path != wantExpanded {
		t.Fatalf("e2e definition = %+v, %v", res, err)
	}
	if res, err := c.MachineLSPReferences(ctx, reg.MachineID, posReq); err != nil || !res.Available || len(res.Locations) != 1 || res.Locations[0].Path != wantExpanded {
		t.Fatalf("e2e references = %+v, %v", res, err)
	}
	if res, err := c.MachineLSPImplementation(ctx, reg.MachineID, posReq); err != nil || !res.Available || len(res.Locations) != 1 || res.Locations[0].Path != wantExpanded {
		t.Fatalf("e2e implementation = %+v, %v", res, err)
	}
	if res, err := c.MachineLSPHover(ctx, reg.MachineID, posReq); err != nil || !res.Available || res.Markdown != wantExpanded {
		t.Fatalf("e2e hover = %+v, %v", res, err)
	}
	if res, err := c.MachineLSPSymbols(ctx, reg.MachineID, docReq); err != nil || !res.Available || len(res.Symbols) != 1 || res.Symbols[0].Name != wantExpanded {
		t.Fatalf("e2e symbols = %+v, %v", res, err)
	}
	if res, err := c.MachineLSPDiagnostics(ctx, reg.MachineID, docReq); err != nil || !res.Available || len(res.Diagnostics) != 1 || res.Diagnostics[0].Message != wantExpanded {
		t.Fatalf("e2e diagnostics = %+v, %v", res, err)
	}

	// Verify end-to-end error mapping across supervisor -> ACP-RPC -> hub -> HTTP.
	for _, tc := range []struct {
		name string
		err  error
		want int
	}{
		{name: "not found", err: errs.ErrNotFound, want: http.StatusNotFound},
		{name: "forbidden", err: errs.ErrForbidden, want: http.StatusForbidden},
		{name: "directory", err: workspace.ErrFileDirectory, want: http.StatusBadRequest},
		{name: "internal", err: errors.New("language server panic"), want: http.StatusServiceUnavailable},
	} {
		t.Run("e2e_"+tc.name, func(t *testing.T) {
			provider.setErr(tc.err)
			if _, err := c.MachineLSPDefinition(ctx, reg.MachineID, posReq); status(t, err) != tc.want {
				t.Fatalf("status = %v, want %d", err, tc.want)
			}
		})
	}
	provider.setErr(nil)

	// Verify a daemon with nil LSPProvider returns 200 OK with Available: false.
	machineToken2, _ := auth.NewToken(auth.PrefixMachine)
	reg2, err := c.RegisterMachine(ctx, protocol.MachineEnrollment{Name: "no-lsp-box", TokenHash: auth.Hash(machineToken2)})
	if err != nil {
		t.Fatal(err)
	}
	sup2 := supervisor.New(ctx, supervisor.Config{
		Send: func(context.Context, protocol.Event) error { return nil },
	})
	defer func() { _ = sup2.Shutdown(context.Background()) }()
	daemonConn2 := conn.New(srv.URL, machineToken2, func(context.Context) protocol.MachineInfo {
		return protocol.MachineInfo{MachineID: reg2.MachineID, Home: "/Users/dev"}
	}, nil)
	daemonCtx2, stopDaemon2 := context.WithCancel(ctx)
	daemonDone2 := make(chan error, 1)
	go func() {
		daemonDone2 <- daemonConn2.Run(daemonCtx2, sup2)
	}()
	defer func() {
		stopDaemon2()
		<-daemonDone2
	}()
	deadline = time.Now().Add(5 * time.Second)
	for {
		ms, err := c.Machines(ctx)
		online := false
		for _, m := range ms {
			if m.ID == reg2.MachineID && m.Online {
				online = true
			}
		}
		if err == nil && online {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("daemon2 did not come online: %+v, %v", ms, err)
		}
		time.Sleep(20 * time.Millisecond)
	}

	if res, err := c.MachineLSPHover(ctx, reg2.MachineID, posReq); err != nil || res.Available {
		t.Fatalf("nil provider hover = %+v, %v; want Available=false", res, err)
	}

	// Verify a machine without an absolute Home rejects ~/ paths with 503.
	machineToken3, _ := auth.NewToken(auth.PrefixMachine)
	reg3, err := c.RegisterMachine(ctx, protocol.MachineEnrollment{Name: "no-home-box", TokenHash: auth.Hash(machineToken3)})
	if err != nil {
		t.Fatal(err)
	}
	sup3 := supervisor.New(ctx, supervisor.Config{
		LSP:  provider,
		Send: func(context.Context, protocol.Event) error { return nil },
	})
	defer func() { _ = sup3.Shutdown(context.Background()) }()
	daemonConn3 := conn.New(srv.URL, machineToken3, func(context.Context) protocol.MachineInfo {
		return protocol.MachineInfo{MachineID: reg3.MachineID}
	}, nil)
	daemonCtx3, stopDaemon3 := context.WithCancel(ctx)
	daemonDone3 := make(chan error, 1)
	go func() {
		daemonDone3 <- daemonConn3.Run(daemonCtx3, sup3)
	}()
	defer func() {
		stopDaemon3()
		<-daemonDone3
	}()
	deadline = time.Now().Add(5 * time.Second)
	for {
		ms, err := c.Machines(ctx)
		online := false
		for _, m := range ms {
			if m.ID == reg3.MachineID && m.Online {
				online = true
			}
		}
		if err == nil && online {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("daemon3 did not come online: %+v, %v", ms, err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if _, err := c.MachineLSPDefinition(ctx, reg3.MachineID, posReq); status(t, err) != http.StatusServiceUnavailable {
		t.Fatalf("missing home tilde path status = %v, want 503", err)
	}
}
