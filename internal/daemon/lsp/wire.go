package lsp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/austiecodes/solax/pkg/protocol"
)

func hasCapability(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	return len(trimmed) > 0 && !bytes.Equal(trimmed, []byte("null")) && !bytes.Equal(trimmed, []byte("false"))
}

type lspInitializeResult struct {
	Capabilities struct {
		DiagnosticProvider json.RawMessage `json:"diagnosticProvider"`
	} `json:"capabilities"`
}

type lspPosition struct {
	Line      int `json:"line"`
	Character int `json:"character"`
}

type lspRange struct {
	Start lspPosition `json:"start"`
	End   lspPosition `json:"end"`
}

func (r lspRange) toProtocol() protocol.LSPRange {
	return protocol.LSPRange{
		Start: protocol.LSPPosition{Line: r.Start.Line, Character: r.Start.Character},
		End:   protocol.LSPPosition{Line: r.End.Line, Character: r.End.Character},
	}
}

type lspTextDocumentIdentifier struct {
	URI string `json:"uri"`
}

type lspVersionedTextDocumentIdentifier struct {
	URI     string `json:"uri"`
	Version int    `json:"version"`
}

type lspTextDocumentItem struct {
	URI        string `json:"uri"`
	LanguageID string `json:"languageId"`
	Version    int    `json:"version"`
	Text       string `json:"text"`
}

type lspDidOpenParams struct {
	TextDocument lspTextDocumentItem `json:"textDocument"`
}

type lspTextDocumentContentChangeEvent struct {
	Text string `json:"text"`
}

type lspDidChangeParams struct {
	TextDocument   lspVersionedTextDocumentIdentifier  `json:"textDocument"`
	ContentChanges []lspTextDocumentContentChangeEvent `json:"contentChanges"`
}

type lspTextDocumentPositionParams struct {
	TextDocument lspTextDocumentIdentifier `json:"textDocument"`
	Position     lspPosition               `json:"position"`
}

type lspReferenceContext struct {
	IncludeDeclaration bool `json:"includeDeclaration"`
}

type lspReferenceParams struct {
	TextDocument lspTextDocumentIdentifier `json:"textDocument"`
	Position     lspPosition               `json:"position"`
	Context      lspReferenceContext       `json:"context"`
}

type lspDocumentSymbolParams struct {
	TextDocument lspTextDocumentIdentifier `json:"textDocument"`
}

type lspLocationOrLink struct {
	URI                  string    `json:"uri"`
	Range                *lspRange `json:"range"`
	TargetURI            string    `json:"targetUri"`
	TargetRange          *lspRange `json:"targetRange"`
	TargetSelectionRange *lspRange `json:"targetSelectionRange"`
}

func parseLocations(raw json.RawMessage) ([]protocol.LSPLocation, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, nil
	}

	var items []lspLocationOrLink
	switch trimmed[0] {
	case '{':
		var single lspLocationOrLink
		if err := json.Unmarshal(trimmed, &single); err != nil {
			return nil, fmt.Errorf("decode location: %w", err)
		}
		items = []lspLocationOrLink{single}
	case '[':
		if err := json.Unmarshal(trimmed, &items); err != nil {
			return nil, fmt.Errorf("decode locations: %w", err)
		}
	default:
		return nil, nil
	}

	out := make([]protocol.LSPLocation, 0, len(items))
	for _, item := range items {
		var rawURI string
		var rng *lspRange
		if item.TargetURI != "" {
			rawURI = item.TargetURI
			if item.TargetSelectionRange != nil {
				rng = item.TargetSelectionRange
			} else {
				rng = item.TargetRange
			}
		} else {
			rawURI = item.URI
			rng = item.Range
		}
		if rawURI == "" || rng == nil {
			continue
		}
		path, ok := uriToPath(rawURI)
		if !ok {
			continue
		}
		out = append(out, protocol.LSPLocation{
			Path:  path,
			Range: rng.toProtocol(),
		})
	}
	return out, nil
}

type lspHoverResponse struct {
	Contents json.RawMessage `json:"contents"`
	Range    *lspRange       `json:"range,omitempty"`
}

func parseHover(raw json.RawMessage) (string, *protocol.LSPRange, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return "", nil, nil
	}
	var resp lspHoverResponse
	if err := json.Unmarshal(trimmed, &resp); err != nil {
		return "", nil, fmt.Errorf("decode hover: %w", err)
	}
	md := parseHoverContents(resp.Contents)
	var rng *protocol.LSPRange
	if resp.Range != nil {
		r := resp.Range.toProtocol()
		rng = &r
	}
	return md, rng, nil
}

func parseHoverContents(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return ""
	}
	switch trimmed[0] {
	case '"':
		var s string
		if err := json.Unmarshal(trimmed, &s); err == nil {
			return strings.TrimSpace(s)
		}
	case '{':
		return parseHoverObject(trimmed)
	case '[':
		var items []json.RawMessage
		if err := json.Unmarshal(trimmed, &items); err != nil {
			return ""
		}
		parts := make([]string, 0, len(items))
		for _, item := range items {
			if part := parseHoverContents(item); part != "" {
				parts = append(parts, part)
			}
		}
		return strings.Join(parts, "\n\n")
	}
	return ""
}

func parseHoverObject(raw []byte) string {
	var obj struct {
		Kind     string `json:"kind"`
		Language string `json:"language"`
		Value    string `json:"value"`
	}
	if err := json.Unmarshal(raw, &obj); err != nil {
		return ""
	}
	value := strings.TrimSpace(obj.Value)
	if value == "" {
		return ""
	}
	if obj.Kind != "" {
		return value
	}
	if obj.Language != "" {
		return fmt.Sprintf("```%s\n%s\n```", obj.Language, value)
	}
	return value
}

type lspSymbolEntry struct {
	Name           string           `json:"name"`
	Detail         string           `json:"detail,omitempty"`
	Kind           int              `json:"kind"`
	Range          *lspRange        `json:"range,omitempty"`
	SelectionRange *lspRange        `json:"selectionRange,omitempty"`
	Children       []lspSymbolEntry `json:"children,omitempty"`

	ContainerName string `json:"containerName,omitempty"`
	Location      *struct {
		URI   string   `json:"uri"`
		Range lspRange `json:"range"`
	} `json:"location,omitempty"`
}

func parseDocumentSymbols(raw json.RawMessage) ([]protocol.LSPDocumentSymbol, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, nil
	}
	var entries []lspSymbolEntry
	if err := json.Unmarshal(trimmed, &entries); err != nil {
		return nil, fmt.Errorf("decode document symbols: %w", err)
	}
	return convertSymbolEntries(entries), nil
}

func convertSymbolEntries(entries []lspSymbolEntry) []protocol.LSPDocumentSymbol {
	if len(entries) == 0 {
		return nil
	}
	out := make([]protocol.LSPDocumentSymbol, 0, len(entries))
	for _, entry := range entries {
		var rng, sel protocol.LSPRange
		detail := entry.Detail
		switch {
		case entry.Range != nil:
			rng = entry.Range.toProtocol()
			if entry.SelectionRange != nil {
				sel = entry.SelectionRange.toProtocol()
			} else {
				sel = rng
			}
		case entry.Location != nil:
			rng = entry.Location.Range.toProtocol()
			sel = rng
			if detail == "" {
				detail = entry.ContainerName
			}
		default:
			continue
		}
		out = append(out, protocol.LSPDocumentSymbol{
			Name:           entry.Name,
			Detail:         detail,
			Kind:           entry.Kind,
			Range:          rng,
			SelectionRange: sel,
			Children:       convertSymbolEntries(entry.Children),
		})
	}
	return out
}

type lspPublishDiagnosticsParams struct {
	URI         string          `json:"uri"`
	Version     *int            `json:"version,omitempty"`
	Diagnostics []lspDiagnostic `json:"diagnostics"`
}

type lspDocumentDiagnosticReport struct {
	Kind     string          `json:"kind"`
	ResultID string          `json:"resultId,omitempty"`
	Items    []lspDiagnostic `json:"items,omitempty"`
}

type lspDiagnostic struct {
	Range    lspRange        `json:"range"`
	Severity int             `json:"severity"`
	Code     json.RawMessage `json:"code,omitempty"`
	Source   string          `json:"source,omitempty"`
	Message  string          `json:"message"`
}

func convertDiagnostics(items []lspDiagnostic) []protocol.LSPDiagnostic {
	if len(items) == 0 {
		return nil
	}
	out := make([]protocol.LSPDiagnostic, 0, len(items))
	for _, d := range items {
		out = append(out, protocol.LSPDiagnostic{
			Range:    d.Range.toProtocol(),
			Severity: d.Severity,
			Code:     parseDiagnosticCode(d.Code),
			Source:   d.Source,
			Message:  d.Message,
		})
	}
	return out
}

func parseDiagnosticCode(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return ""
	}
	if trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err == nil {
			return s
		}
		return ""
	}
	var n int64
	if err := json.Unmarshal(trimmed, &n); err == nil {
		return strconv.FormatInt(n, 10)
	}
	return string(trimmed)
}
