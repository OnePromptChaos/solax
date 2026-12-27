package daemon

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/austiecodes/solax/internal/daemon/workspace"
	"github.com/austiecodes/solax/internal/daemonrpc"
	"github.com/austiecodes/solax/internal/errs"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/acprpc"
	"github.com/austiecodes/solax/pkg/protocol"
)

func mustRPCParams(t *testing.T, v any) jsontext.Value {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestReadFileError(t *testing.T) {
	for _, tt := range []struct {
		name string
		err  error
		code acp.ErrorCode
	}{
		{name: "invalid", err: errs.ErrInvalid, code: acp.ErrorCodeInvalidParams},
		{name: "missing", err: errs.ErrNotFound, code: acp.ErrorCodeResourceNotFound},
		{name: "permission", err: workspace.ErrFilePermission, code: daemonrpc.ReadFilePermissionDenied},
		{name: "directory", err: workspace.ErrFileDirectory, code: daemonrpc.ReadFileDirectory},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := readFileError(tt.err)
			if got.Code != tt.code {
				t.Fatalf("code = %v, want %v", got.Code, tt.code)
			}
		})
	}
	if got := readFileError(errors.New("disk failure")); got.Code != acp.ErrorCodeInternalError {
		t.Fatalf("unknown code = %v", got.Code)
	}
}

func TestHandleRPCNilLSPReturnsUnavailable(t *testing.T) {
	ctx := context.Background()
	d := &Daemon{}
	posParams := mustRPCParams(t, protocol.LSPPositionRequest{Path: "/repo/main.go", Line: 2, Character: 4})
	docParams := mustRPCParams(t, protocol.LSPDocumentRequest{Path: "/repo/main.go"})

	for _, tc := range []struct {
		method string
		params jsontext.Value
		want   any
	}{
		{method: daemonrpc.LSPDefinition, params: posParams, want: protocol.LSPLocationsResult{Available: false}},
		{method: daemonrpc.LSPReferences, params: posParams, want: protocol.LSPLocationsResult{Available: false}},
		{method: daemonrpc.LSPImplementation, params: posParams, want: protocol.LSPLocationsResult{Available: false}},
		{method: daemonrpc.LSPHover, params: posParams, want: protocol.LSPHoverResult{Available: false}},
		{method: daemonrpc.LSPDocumentSymbols, params: docParams, want: protocol.LSPSymbolsResult{Available: false}},
		{method: daemonrpc.LSPDiagnostics, params: docParams, want: protocol.LSPDiagnosticsResult{Available: false}},
	} {
		t.Run(tc.method, func(t *testing.T) {
			res, rpcErr := d.HandleRPC(ctx, acprpc.Message{
				ID:     jsontext.Value("1"),
				Method: tc.method,
				Params: tc.params,
			}, nil)
			if rpcErr != nil {
				t.Fatalf("unexpected RPC error: %+v", rpcErr)
			}
			if !reflect.DeepEqual(res, tc.want) {
				t.Fatalf("result = %#v, want %#v", res, tc.want)
			}
		})
	}
}

func TestHandleRPCLSPValidationAndErrors(t *testing.T) {
	ctx := context.Background()
	d := &Daemon{}

	for _, tc := range []struct {
		name   string
		method string
		params jsontext.Value
	}{
		{name: "bad json", method: daemonrpc.LSPDefinition, params: jsontext.Value(`{"line":"bad"}`)},
		{name: "empty path", method: daemonrpc.LSPDefinition, params: mustRPCParams(t, protocol.LSPPositionRequest{Path: " ", Line: 0, Character: 0})},
		{name: "long path", method: daemonrpc.LSPHover, params: mustRPCParams(t, protocol.LSPPositionRequest{Path: "/" + strings.Repeat("a", 4096), Line: 0, Character: 0})},
		{name: "negative line", method: daemonrpc.LSPReferences, params: mustRPCParams(t, protocol.LSPPositionRequest{Path: "/a.go", Line: -1, Character: 0})},
		{name: "negative character", method: daemonrpc.LSPImplementation, params: mustRPCParams(t, protocol.LSPPositionRequest{Path: "/a.go", Line: 0, Character: -1})},
		{name: "doc empty path", method: daemonrpc.LSPDocumentSymbols, params: mustRPCParams(t, protocol.LSPDocumentRequest{Path: ""})},
		{name: "doc long path", method: daemonrpc.LSPDiagnostics, params: mustRPCParams(t, protocol.LSPDocumentRequest{Path: "/" + strings.Repeat("a", 4096)})},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, rpcErr := d.HandleRPC(ctx, acprpc.Message{
				ID:     jsontext.Value("2"),
				Method: tc.method,
				Params: tc.params,
			}, nil)
			if rpcErr == nil || rpcErr.Code != acp.ErrorCodeInvalidParams {
				t.Fatalf("rpcErr = %+v, want InvalidParams", rpcErr)
			}
		})
	}

	for _, tc := range []struct {
		name string
		err  error
		code acp.ErrorCode
	}{
		{name: "canceled", err: context.Canceled, code: acp.ErrorCodeRequestCancelled},
		{name: "deadline", err: context.DeadlineExceeded, code: acp.ErrorCodeRequestCancelled},
		{name: "invalid", err: errs.ErrInvalid, code: acp.ErrorCodeInvalidParams},
		{name: "not found", err: errs.ErrNotFound, code: acp.ErrorCodeResourceNotFound},
		{name: "os not exist", err: os.ErrNotExist, code: acp.ErrorCodeResourceNotFound},
		{name: "forbidden", err: errs.ErrForbidden, code: daemonrpc.ReadFilePermissionDenied},
		{name: "os permission", err: os.ErrPermission, code: daemonrpc.ReadFilePermissionDenied},
		{name: "file permission", err: workspace.ErrFilePermission, code: daemonrpc.ReadFilePermissionDenied},
		{name: "directory", err: workspace.ErrFileDirectory, code: daemonrpc.ReadFileDirectory},
		{name: "internal", err: errors.New("server crashed"), code: acp.ErrorCodeInternalError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rpcErr := LSPError(tc.err)
			if rpcErr == nil || rpcErr.Code != tc.code {
				t.Fatalf("rpcErr = %+v, want code %v", rpcErr, tc.code)
			}
		})
	}
}

func TestHandleRPCListWorkspaceFiles(t *testing.T) {
	ctx := context.Background()
	d := &Daemon{}
	root := t.TempDir()
	if err := os.WriteFile(root+"/alpha.go", []byte("package a\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	res, rpcErr := d.HandleRPC(ctx, acprpc.Message{
		ID:     jsontext.Value("10"),
		Method: daemonrpc.ListWorkspaceFiles,
		Params: mustRPCParams(t, protocol.WorkspaceFilesRequest{Path: root, Query: "alp"}),
	}, nil)
	if rpcErr != nil {
		t.Fatalf("unexpected rpcErr: %+v", rpcErr)
	}
	got, ok := res.(protocol.WorkspaceFilesResult)
	if !ok || len(got.Entries) != 1 || got.Entries[0].Path != "alpha.go" {
		t.Fatalf("result = %#v", res)
	}

	for _, tc := range []struct {
		name   string
		params jsontext.Value
		code   acp.ErrorCode
	}{
		{name: "bad json", params: jsontext.Value(`{"limit":"bad"}`), code: acp.ErrorCodeInvalidParams},
		{name: "relative path", params: mustRPCParams(t, protocol.WorkspaceFilesRequest{Path: "relative"}), code: acp.ErrorCodeInvalidParams},
		{name: "missing path", params: mustRPCParams(t, protocol.WorkspaceFilesRequest{Path: root + "/does-not-exist"}), code: acp.ErrorCodeResourceNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, rpcErr := d.HandleRPC(ctx, acprpc.Message{
				ID:     jsontext.Value("11"),
				Method: daemonrpc.ListWorkspaceFiles,
				Params: tc.params,
			}, nil)
			if rpcErr == nil || rpcErr.Code != tc.code {
				t.Fatalf("rpcErr = %+v, want code %v", rpcErr, tc.code)
			}
		})
	}
}
