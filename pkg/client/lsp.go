package client

import (
	"context"
	"net/http"

	"github.com/austiecodes/solax/pkg/protocol"
)

func (c *Client) MachineLSPDefinition(ctx context.Context, machineID string, req protocol.LSPPositionRequest) (protocol.LSPLocationsResult, error) {
	var out protocol.LSPLocationsResult
	return out, c.do(ctx, http.MethodPost, "/v1/machines/"+esc(machineID)+"/lsp/definition", nil, req, &out)
}

func (c *Client) MachineLSPReferences(ctx context.Context, machineID string, req protocol.LSPPositionRequest) (protocol.LSPLocationsResult, error) {
	var out protocol.LSPLocationsResult
	return out, c.do(ctx, http.MethodPost, "/v1/machines/"+esc(machineID)+"/lsp/references", nil, req, &out)
}

func (c *Client) MachineLSPImplementation(ctx context.Context, machineID string, req protocol.LSPPositionRequest) (protocol.LSPLocationsResult, error) {
	var out protocol.LSPLocationsResult
	return out, c.do(ctx, http.MethodPost, "/v1/machines/"+esc(machineID)+"/lsp/implementation", nil, req, &out)
}

func (c *Client) MachineLSPHover(ctx context.Context, machineID string, req protocol.LSPPositionRequest) (protocol.LSPHoverResult, error) {
	var out protocol.LSPHoverResult
	return out, c.do(ctx, http.MethodPost, "/v1/machines/"+esc(machineID)+"/lsp/hover", nil, req, &out)
}

func (c *Client) MachineLSPSymbols(ctx context.Context, machineID string, req protocol.LSPDocumentRequest) (protocol.LSPSymbolsResult, error) {
	var out protocol.LSPSymbolsResult
	return out, c.do(ctx, http.MethodPost, "/v1/machines/"+esc(machineID)+"/lsp/symbols", nil, req, &out)
}

func (c *Client) MachineLSPDiagnostics(ctx context.Context, machineID string, req protocol.LSPDocumentRequest) (protocol.LSPDiagnosticsResult, error) {
	var out protocol.LSPDiagnosticsResult
	return out, c.do(ctx, http.MethodPost, "/v1/machines/"+esc(machineID)+"/lsp/diagnostics", nil, req, &out)
}
