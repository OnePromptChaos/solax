package daemon

import (
	"context"
	"encoding/json/v2"
	"errors"
	"os"
	"strings"

	"github.com/austiecodes/solax/internal/daemon/workspace"
	"github.com/austiecodes/solax/internal/daemonrpc"
	"github.com/austiecodes/solax/internal/errs"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/acprpc"
	"github.com/austiecodes/solax/pkg/protocol"
)

func (d *Daemon) HandleRPC(ctx context.Context, msg acprpc.Message, notify func(acp.UpdateSessionNotification) error) (any, *acprpc.Error) {
	invalid := &acprpc.Error{Code: acp.ErrorCodeInvalidParams, Message: "Invalid parameters for " + msg.Method}
	if (msg.ID == nil) != (msg.Method == acp.AgentMethodsSessionCancel) {
		return nil, &acprpc.Error{Code: acp.ErrorCodeInvalidRequest, Message: "Expected a request ID except for session/cancel"}
	}
	switch msg.Method {
	case daemonrpc.GetRuntimeConfigs:
		res, err := d.GetRuntimeConfigs(ctx)
		if err == nil {
			return res, nil
		}
		return nil, runtimeConfigError(err)
	case daemonrpc.UpdateRuntimeConfig:
		var req protocol.UpdateRuntimeConfigRequest
		if err := json.Unmarshal(msg.Params, &req); err != nil || strings.TrimSpace(string(req.Runtime)) == "" {
			return nil, invalid
		}
		res, err := d.UpdateRuntimeConfig(ctx, req)
		if err == nil {
			return res, nil
		}
		return nil, runtimeConfigError(err)
	case daemonrpc.ListDirectories:
		var req protocol.DirectoryRequest
		if err := json.Unmarshal(msg.Params, &req); err != nil {
			return nil, invalid
		}
		list, err := workspace.ListDirectories(ctx, req)
		switch {
		case err == nil:
			return list, nil
		case errors.Is(err, errs.ErrInvalid):
			return nil, invalid
		case errors.Is(err, context.Canceled):
			return nil, &acprpc.Error{Code: acp.ErrorCodeRequestCancelled, Message: "Directory request cancelled"}
		case errors.Is(err, os.ErrPermission):
			return nil, &acprpc.Error{Code: daemonrpc.ReadFilePermissionDenied, Message: "Permission denied"}
		default:
			return nil, &acprpc.Error{Code: acp.ErrorCodeResourceNotFound, Message: "Cannot read the directory"}
		}
	case daemonrpc.ListWorkspaceFiles:
		var req protocol.WorkspaceFilesRequest
		if err := json.Unmarshal(msg.Params, &req); err != nil {
			return nil, invalid
		}
		files, err := workspace.ListWorkspaceFiles(ctx, req)
		if err == nil {
			return files, nil
		}
		return nil, readFileError(err)
	case daemonrpc.ReadFile:
		var req protocol.FileReadRequest
		if err := json.Unmarshal(msg.Params, &req); err != nil {
			return nil, invalid
		}
		file, err := workspace.ReadFile(ctx, req)
		if err == nil {
			return file, nil
		}
		return nil, readFileError(err)
	case daemonrpc.GitStatus:
		var req protocol.GitStatusRequest
		if err := json.Unmarshal(msg.Params, &req); err != nil {
			return nil, invalid
		}
		status, err := workspace.GitStatus(ctx, req)
		if err == nil {
			return status, nil
		}
		return nil, readFileError(err)
	case daemonrpc.GitDiff:
		var req protocol.GitDiffRequest
		if err := json.Unmarshal(msg.Params, &req); err != nil {
			return nil, invalid
		}
		diff, err := workspace.GitDiff(ctx, req)
		if err == nil {
			return diff, nil
		}
		return nil, readFileError(err)
	case daemonrpc.LSPDefinition:
		return handlePositionLSP(ctx, msg, invalid, d.lsp != nil, func(req protocol.LSPPositionRequest) (protocol.LSPLocationsResult, error) {
			return d.lsp.Definition(ctx, req)
		})
	case daemonrpc.LSPReferences:
		return handlePositionLSP(ctx, msg, invalid, d.lsp != nil, func(req protocol.LSPPositionRequest) (protocol.LSPLocationsResult, error) {
			return d.lsp.References(ctx, req)
		})
	case daemonrpc.LSPImplementation:
		return handlePositionLSP(ctx, msg, invalid, d.lsp != nil, func(req protocol.LSPPositionRequest) (protocol.LSPLocationsResult, error) {
			return d.lsp.Implementation(ctx, req)
		})
	case daemonrpc.LSPHover:
		return handlePositionLSP(ctx, msg, invalid, d.lsp != nil, func(req protocol.LSPPositionRequest) (protocol.LSPHoverResult, error) {
			return d.lsp.Hover(ctx, req)
		})
	case daemonrpc.LSPDocumentSymbols:
		return handleDocumentLSP(ctx, msg, invalid, d.lsp != nil, func(req protocol.LSPDocumentRequest) (protocol.LSPSymbolsResult, error) {
			return d.lsp.DocumentSymbols(ctx, req)
		})
	case daemonrpc.LSPDiagnostics:
		return handleDocumentLSP(ctx, msg, invalid, d.lsp != nil, func(req protocol.LSPDocumentRequest) (protocol.LSPDiagnosticsResult, error) {
			return d.lsp.Diagnostics(ctx, req)
		})
	default:
		if d.sup == nil {
			return nil, &acprpc.Error{Code: acp.ErrorCodeMethodNotFound, Message: "Unknown method"}
		}
		return d.sup.Handle(ctx, msg, notify)
	}
}

func handlePositionLSP[T any](_ context.Context, msg acprpc.Message, invalid *acprpc.Error, hasLSP bool, call func(protocol.LSPPositionRequest) (T, error)) (any, *acprpc.Error) {
	var req protocol.LSPPositionRequest
	if err := json.Unmarshal(msg.Params, &req); err != nil || !validLSPPosition(req) {
		return nil, invalid
	}
	if !hasLSP {
		var zero T
		return zero, nil
	}
	res, err := call(req)
	if err != nil {
		return nil, LSPError(err)
	}
	return res, nil
}

func handleDocumentLSP[T any](_ context.Context, msg acprpc.Message, invalid *acprpc.Error, hasLSP bool, call func(protocol.LSPDocumentRequest) (T, error)) (any, *acprpc.Error) {
	var req protocol.LSPDocumentRequest
	if err := json.Unmarshal(msg.Params, &req); err != nil || !validLSPDocument(req) {
		return nil, invalid
	}
	if !hasLSP {
		var zero T
		return zero, nil
	}
	res, err := call(req)
	if err != nil {
		return nil, LSPError(err)
	}
	return res, nil
}

func validLSPPosition(req protocol.LSPPositionRequest) bool {
	return strings.TrimSpace(req.Path) != "" && len(req.Path) <= 4096 && req.Line >= 0 && req.Character >= 0
}

func validLSPDocument(req protocol.LSPDocumentRequest) bool {
	return strings.TrimSpace(req.Path) != "" && len(req.Path) <= 4096
}

func runtimeConfigError(err error) *acprpc.Error {
	switch {
	case errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded):
		return &acprpc.Error{Code: acp.ErrorCodeRequestCancelled, Message: "Runtime configuration request cancelled"}
	case errors.Is(err, errs.ErrInvalid):
		return &acprpc.Error{Code: acp.ErrorCodeInvalidParams, Message: err.Error()}
	case errors.Is(err, errors.ErrUnsupported):
		return &acprpc.Error{Code: acp.ErrorCodeMethodNotFound, Message: err.Error()}
	default:
		return &acprpc.Error{Code: acp.ErrorCodeInternalError, Message: err.Error()}
	}
}

func readFileError(err error) *acprpc.Error {
	switch {
	case errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded):
		return &acprpc.Error{Code: acp.ErrorCodeRequestCancelled, Message: "File request cancelled"}
	case errors.Is(err, errs.ErrInvalid):
		return &acprpc.Error{Code: acp.ErrorCodeInvalidParams, Message: "Invalid file request"}
	case errors.Is(err, errs.ErrNotFound):
		return &acprpc.Error{Code: acp.ErrorCodeResourceNotFound, Message: "File not found"}
	case errors.Is(err, workspace.ErrFilePermission):
		return &acprpc.Error{Code: daemonrpc.ReadFilePermissionDenied, Message: "Permission denied"}
	case errors.Is(err, workspace.ErrFileDirectory):
		return &acprpc.Error{Code: daemonrpc.ReadFileDirectory, Message: "Path is a directory"}
	default:
		return &acprpc.Error{Code: acp.ErrorCodeInternalError, Message: "Cannot read the file"}
	}
}

func LSPError(err error) *acprpc.Error {
	switch {
	case errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded):
		return &acprpc.Error{Code: acp.ErrorCodeRequestCancelled, Message: "LSP request cancelled"}
	case errors.Is(err, errs.ErrInvalid):
		return &acprpc.Error{Code: acp.ErrorCodeInvalidParams, Message: "Invalid LSP request"}
	case errors.Is(err, errs.ErrNotFound) || errors.Is(err, os.ErrNotExist):
		return &acprpc.Error{Code: acp.ErrorCodeResourceNotFound, Message: "File not found"}
	case errors.Is(err, errs.ErrForbidden) || errors.Is(err, os.ErrPermission) || errors.Is(err, workspace.ErrFilePermission):
		return &acprpc.Error{Code: daemonrpc.ReadFilePermissionDenied, Message: "Permission denied"}
	case errors.Is(err, workspace.ErrFileDirectory):
		return &acprpc.Error{Code: daemonrpc.ReadFileDirectory, Message: "Path is a directory"}
	default:
		return &acprpc.Error{Code: acp.ErrorCodeInternalError, Message: "LSP request failed"}
	}
}
