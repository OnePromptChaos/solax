package client

import (
	"context"
	"net/http"

	"github.com/austiecodes/solax/pkg/protocol"
)

// MachineLSPDefinition queries go-to-definition results on a remote machine.
func (c *Client) MachineLSPDefinition(ctx context.Context, machineID string, req protocol.LSPPositionRequest) (protocol.LSPLocationsResult, error) {
	var out protocol.LSPLocationsResult
	return out, c.do(ctx, http.MethodPost, "/v1/machines/"+esc(machineID)+"/lsp/definition", nil, req, &out)
}

// MachineLSPReferences queries symbol references on a remote machine.
func (c *Client) MachineLSPReferences(ctx context.Context, machineID string, req protocol.LSPPositionRequest) (protocol.LSPLocationsResult, error) {
	var out protocol.LSPLocationsResult
	return out, c.do(ctx, http.MethodPost, "/v1/machines/"+esc(machineID)+"/lsp/references", nil, req, &out)
}

// MachineLSPImplementation queries symbol implementations on a remote machine.
func (c *Client) MachineLSPImplementation(ctx context.Context, machineID string, req protocol.LSPPositionRequest) (protocol.LSPLocationsResult, error) {
	var out protocol.LSPLocationsResult
	return out, c.do(ctx, http.MethodPost, "/v1/machines/"+esc(machineID)+"/lsp/implementation", nil, req, &out)
}

// MachineLSPHover queries hover documentation at a document position on a remote machine.
func (c *Client) MachineLSPHover(ctx context.Context, machineID string, req protocol.LSPPositionRequest) (protocol.LSPHoverResult, error) {
	var out protocol.LSPHoverResult
	return out, c.do(ctx, http.MethodPost, "/v1/machines/"+esc(machineID)+"/lsp/hover", nil, req, &out)
}

// MachineLSPSymbols queries document symbols for a file on a remote machine.
func (c *Client) MachineLSPSymbols(ctx context.Context, machineID string, req protocol.LSPDocumentRequest) (protocol.LSPSymbolsResult, error) {
	var out protocol.LSPSymbolsResult
	return out, c.do(ctx, http.MethodPost, "/v1/machines/"+esc(machineID)+"/lsp/symbols", nil, req, &out)
}

// MachineLSPDiagnostics queries diagnostics for a file on a remote machine.
func (c *Client) MachineLSPDiagnostics(ctx context.Context, machineID string, req protocol.LSPDocumentRequest) (protocol.LSPDiagnosticsResult, error) {
	var out protocol.LSPDiagnosticsResult
	return out, c.do(ctx, http.MethodPost, "/v1/machines/"+esc(machineID)+"/lsp/diagnostics", nil, req, &out)
}
