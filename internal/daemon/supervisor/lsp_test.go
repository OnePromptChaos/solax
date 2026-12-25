package supervisor

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/austiecodes/solax/internal/acprpc"
	"github.com/austiecodes/solax/internal/daemon/workspace"
	"github.com/austiecodes/solax/internal/errs"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/protocol"
)

type fakeLSPProvider struct {
	lastPosReq protocol.LSPPositionRequest
	lastDocReq protocol.LSPDocumentRequest
	lastMethod string

	defRes   protocol.LSPLocationsResult
	refRes   protocol.LSPLocationsResult
	implRes  protocol.LSPLocationsResult
	hoverRes protocol.LSPHoverResult
	symRes   protocol.LSPSymbolsResult
	diagRes  protocol.LSPDiagnosticsResult
	err      error
}

func (f *fakeLSPProvider) Definition(_ context.Context, req protocol.LSPPositionRequest) (protocol.LSPLocationsResult, error) {
	f.lastMethod, f.lastPosReq = acprpc.LSPDefinition, req
	return f.defRes, f.err
}

func (f *fakeLSPProvider) References(_ context.Context, req protocol.LSPPositionRequest) (protocol.LSPLocationsResult, error) {
	f.lastMethod, f.lastPosReq = acprpc.LSPReferences, req
	return f.refRes, f.err
}

func (f *fakeLSPProvider) Implementation(_ context.Context, req protocol.LSPPositionRequest) (protocol.LSPLocationsResult, error) {
	f.lastMethod, f.lastPosReq = acprpc.LSPImplementation, req
	return f.implRes, f.err
}

func (f *fakeLSPProvider) Hover(_ context.Context, req protocol.LSPPositionRequest) (protocol.LSPHoverResult, error) {
	f.lastMethod, f.lastPosReq = acprpc.LSPHover, req
	return f.hoverRes, f.err
}

func (f *fakeLSPProvider) DocumentSymbols(_ context.Context, req protocol.LSPDocumentRequest) (protocol.LSPSymbolsResult, error) {
	f.lastMethod, f.lastDocReq = acprpc.LSPDocumentSymbols, req
	return f.symRes, f.err
}

func (f *fakeLSPProvider) Diagnostics(_ context.Context, req protocol.LSPDocumentRequest) (protocol.LSPDiagnosticsResult, error) {
	f.lastMethod, f.lastDocReq = acprpc.LSPDiagnostics, req
	return f.diagRes, f.err
}

func mustParams(t *testing.T, v any) jsontext.Value {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestHandleLSPNilProviderReturnsUnavailable(t *testing.T) {
	ctx := context.Background()
	s := New(ctx, Config{Send: (&sink{}).Send})
	posParams := mustParams(t, protocol.LSPPositionRequest{Path: "/repo/main.go", Line: 2, Character: 4})
	docParams := mustParams(t, protocol.LSPDocumentRequest{Path: "/repo/main.go"})

	for _, tc := range []struct {
		method string
		params jsontext.Value
		want   any
	}{
		{method: acprpc.LSPDefinition, params: posParams, want: protocol.LSPLocationsResult{Available: false}},
		{method: acprpc.LSPReferences, params: posParams, want: protocol.LSPLocationsResult{Available: false}},
		{method: acprpc.LSPImplementation, params: posParams, want: protocol.LSPLocationsResult{Available: false}},
		{method: acprpc.LSPHover, params: posParams, want: protocol.LSPHoverResult{Available: false}},
		{method: acprpc.LSPDocumentSymbols, params: docParams, want: protocol.LSPSymbolsResult{Available: false}},
		{method: acprpc.LSPDiagnostics, params: docParams, want: protocol.LSPDiagnosticsResult{Available: false}},
	} {
		t.Run(tc.method, func(t *testing.T) {
			res, rpcErr := s.Handle(ctx, acprpc.Message{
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

func TestHandleLSPDispatch(t *testing.T) {
	ctx := context.Background()
	provider := &fakeLSPProvider{
		defRes:   protocol.LSPLocationsResult{Available: true, Language: "go", Server: "gopls", Locations: []protocol.LSPLocation{{Path: "/repo/def.go"}}},
		refRes:   protocol.LSPLocationsResult{Available: true, Language: "go", Server: "gopls", Locations: []protocol.LSPLocation{{Path: "/repo/ref.go"}}},
		implRes:  protocol.LSPLocationsResult{Available: true, Language: "go", Server: "gopls", Locations: []protocol.LSPLocation{{Path: "/repo/impl.go"}}},
		hoverRes: protocol.LSPHoverResult{Available: true, Language: "go", Server: "gopls", Markdown: "doc"},
		symRes:   protocol.LSPSymbolsResult{Available: true, Language: "go", Server: "gopls", Symbols: []protocol.LSPDocumentSymbol{{Name: "Run", Kind: 12}}},
		diagRes:  protocol.LSPDiagnosticsResult{Available: true, Language: "go", Server: "gopls", Diagnostics: []protocol.LSPDiagnostic{{Message: "unused", Severity: 2}}},
	}
	s := New(ctx, Config{LSP: provider, Send: (&sink{}).Send})

	posReq := protocol.LSPPositionRequest{Path: "/repo/main.go", Line: 5, Character: 3, IncludeDeclaration: true}
	docReq := protocol.LSPDocumentRequest{Path: "/repo/main.go"}

	for _, tc := range []struct {
		method string
		params jsontext.Value
		want   any
		isDoc  bool
	}{
		{method: acprpc.LSPDefinition, params: mustParams(t, posReq), want: provider.defRes},
		{method: acprpc.LSPReferences, params: mustParams(t, posReq), want: provider.refRes},
		{method: acprpc.LSPImplementation, params: mustParams(t, posReq), want: provider.implRes},
		{method: acprpc.LSPHover, params: mustParams(t, posReq), want: provider.hoverRes},
		{method: acprpc.LSPDocumentSymbols, params: mustParams(t, docReq), want: provider.symRes, isDoc: true},
		{method: acprpc.LSPDiagnostics, params: mustParams(t, docReq), want: provider.diagRes, isDoc: true},
	} {
		t.Run(tc.method, func(t *testing.T) {
			res, rpcErr := s.Handle(ctx, acprpc.Message{
				ID:     jsontext.Value("7"),
				Method: tc.method,
				Params: tc.params,
			}, nil)
			if rpcErr != nil {
				t.Fatalf("unexpected RPC error: %+v", rpcErr)
			}
			if !reflect.DeepEqual(res, tc.want) {
				t.Fatalf("result = %#v, want %#v", res, tc.want)
			}
			if provider.lastMethod != tc.method {
				t.Fatalf("method = %q, want %q", provider.lastMethod, tc.method)
			}
			if tc.isDoc {
				if !reflect.DeepEqual(provider.lastDocReq, docReq) {
					t.Fatalf("doc req = %+v, want %+v", provider.lastDocReq, docReq)
				}
			} else {
				if !reflect.DeepEqual(provider.lastPosReq, posReq) {
					t.Fatalf("pos req = %+v, want %+v", provider.lastPosReq, posReq)
				}
			}
		})
	}
}

func TestHandleLSPValidationAndErrors(t *testing.T) {
	ctx := context.Background()
	provider := &fakeLSPProvider{}
	s := New(ctx, Config{LSP: provider, Send: (&sink{}).Send})

	for _, tc := range []struct {
		name   string
		method string
		params jsontext.Value
	}{
		{name: "bad json", method: acprpc.LSPDefinition, params: jsontext.Value(`{"line":"bad"}`)},
		{name: "empty path", method: acprpc.LSPDefinition, params: mustParams(t, protocol.LSPPositionRequest{Path: " ", Line: 0, Character: 0})},
		{name: "long path", method: acprpc.LSPHover, params: mustParams(t, protocol.LSPPositionRequest{Path: "/" + strings.Repeat("a", 4096), Line: 0, Character: 0})},
		{name: "negative line", method: acprpc.LSPReferences, params: mustParams(t, protocol.LSPPositionRequest{Path: "/a.go", Line: -1, Character: 0})},
		{name: "negative character", method: acprpc.LSPImplementation, params: mustParams(t, protocol.LSPPositionRequest{Path: "/a.go", Line: 0, Character: -1})},
		{name: "doc empty path", method: acprpc.LSPDocumentSymbols, params: mustParams(t, protocol.LSPDocumentRequest{Path: ""})},
		{name: "doc long path", method: acprpc.LSPDiagnostics, params: mustParams(t, protocol.LSPDocumentRequest{Path: "/" + strings.Repeat("a", 4096)})},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, rpcErr := s.Handle(ctx, acprpc.Message{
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
		{name: "forbidden", err: errs.ErrForbidden, code: acprpc.ReadFilePermissionDenied},
		{name: "os permission", err: os.ErrPermission, code: acprpc.ReadFilePermissionDenied},
		{name: "file permission", err: workspace.ErrFilePermission, code: acprpc.ReadFilePermissionDenied},
		{name: "directory", err: workspace.ErrFileDirectory, code: acprpc.ReadFileDirectory},
		{name: "internal", err: errors.New("server crashed"), code: acp.ErrorCodeInternalError},
	} {
		t.Run(tc.name, func(t *testing.T) {
			provider.err = tc.err
			_, rpcErr := s.Handle(ctx, acprpc.Message{
				ID:     jsontext.Value("3"),
				Method: acprpc.LSPDefinition,
				Params: mustParams(t, protocol.LSPPositionRequest{Path: "/repo/main.go", Line: 1, Character: 2}),
			}, nil)
			if rpcErr == nil || rpcErr.Code != tc.code {
				t.Fatalf("rpcErr = %+v, want code %v", rpcErr, tc.code)
			}
		})
	}
}
