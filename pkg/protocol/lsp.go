package protocol

// LSPPosition identifies a zero-based line and UTF-16 character offset in a document.
type LSPPosition struct {
	Line      int `json:"line"`
	Character int `json:"character"`
}

// LSPRange identifies a text span between two positions in a document.
type LSPRange struct {
	Start LSPPosition `json:"start"`
	End   LSPPosition `json:"end"`
}

// LSPLocation identifies a file path, range, and optional source line preview.
type LSPLocation struct {
	Path    string   `json:"path"`
	Range   LSPRange `json:"range"`
	Preview string   `json:"preview,omitempty"`
}

// LSPPositionRequest requests a language server query at a document position.
type LSPPositionRequest struct {
	Path               string `json:"path"`
	Line               int    `json:"line"`
	Character          int    `json:"character"`
	IncludeDeclaration bool   `json:"include_declaration,omitempty"`
}

// LSPDocumentRequest requests a language server query for a full document.
type LSPDocumentRequest struct {
	Path string `json:"path"`
}

// LSPLocationsResult returns locations found by a language server query.
type LSPLocationsResult struct {
	Available bool          `json:"available"`
	Language  string        `json:"language,omitempty"`
	Server    string        `json:"server,omitempty"`
	Locations []LSPLocation `json:"locations,omitempty"`
}

// LSPHoverResult returns hover documentation for a document position.
type LSPHoverResult struct {
	Available bool      `json:"available"`
	Language  string    `json:"language,omitempty"`
	Server    string    `json:"server,omitempty"`
	Markdown  string    `json:"markdown,omitempty"`
	Range     *LSPRange `json:"range,omitempty"`
}

// LSPDocumentSymbol represents a named symbol and its child symbols in a document.
type LSPDocumentSymbol struct {
	Name           string              `json:"name"`
	Detail         string              `json:"detail,omitempty"`
	Kind           int                 `json:"kind"`
	Range          LSPRange            `json:"range"`
	SelectionRange LSPRange            `json:"selection_range"`
	Children       []LSPDocumentSymbol `json:"children,omitempty"`
}

// LSPSymbolsResult returns the document symbol tree from a language server.
type LSPSymbolsResult struct {
	Available bool                `json:"available"`
	Language  string              `json:"language,omitempty"`
	Server    string              `json:"server,omitempty"`
	Symbols   []LSPDocumentSymbol `json:"symbols,omitempty"`
}

// LSPDiagnostic represents a compiler or analyzer diagnostic for a document range.
type LSPDiagnostic struct {
	Range    LSPRange `json:"range"`
	Severity int      `json:"severity"`
	Code     string   `json:"code,omitempty"`
	Source   string   `json:"source,omitempty"`
	Message  string   `json:"message"`
}

// LSPDiagnosticsResult returns diagnostics reported by a language server.
type LSPDiagnosticsResult struct {
	Available   bool            `json:"available"`
	Language    string          `json:"language,omitempty"`
	Server      string          `json:"server,omitempty"`
	Diagnostics []LSPDiagnostic `json:"diagnostics,omitempty"`
}
