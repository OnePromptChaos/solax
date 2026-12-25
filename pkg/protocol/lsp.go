package protocol

type LSPPosition struct {
	Line      int `json:"line"`
	Character int `json:"character"`
}

type LSPRange struct {
	Start LSPPosition `json:"start"`
	End   LSPPosition `json:"end"`
}

type LSPLocation struct {
	Path    string   `json:"path"`
	Range   LSPRange `json:"range"`
	Preview string   `json:"preview,omitempty"`
}

type LSPPositionRequest struct {
	Path               string `json:"path"`
	Line               int    `json:"line"`
	Character          int    `json:"character"`
	IncludeDeclaration bool   `json:"include_declaration,omitempty"`
}

type LSPDocumentRequest struct {
	Path string `json:"path"`
}

type LSPLocationsResult struct {
	Available bool          `json:"available"`
	Language  string        `json:"language,omitempty"`
	Server    string        `json:"server,omitempty"`
	Locations []LSPLocation `json:"locations,omitempty"`
}

type LSPHoverResult struct {
	Available bool      `json:"available"`
	Language  string    `json:"language,omitempty"`
	Server    string    `json:"server,omitempty"`
	Markdown  string    `json:"markdown,omitempty"`
	Range     *LSPRange `json:"range,omitempty"`
}

type LSPDocumentSymbol struct {
	Name           string              `json:"name"`
	Detail         string              `json:"detail,omitempty"`
	Kind           int                 `json:"kind"`
	Range          LSPRange            `json:"range"`
	SelectionRange LSPRange            `json:"selection_range"`
	Children       []LSPDocumentSymbol `json:"children,omitempty"`
}

type LSPSymbolsResult struct {
	Available bool                `json:"available"`
	Language  string              `json:"language,omitempty"`
	Server    string              `json:"server,omitempty"`
	Symbols   []LSPDocumentSymbol `json:"symbols,omitempty"`
}

type LSPDiagnostic struct {
	Range    LSPRange `json:"range"`
	Severity int      `json:"severity"`
	Code     string   `json:"code,omitempty"`
	Source   string   `json:"source,omitempty"`
	Message  string   `json:"message"`
}

type LSPDiagnosticsResult struct {
	Available   bool            `json:"available"`
	Language    string          `json:"language,omitempty"`
	Server      string          `json:"server,omitempty"`
	Diagnostics []LSPDiagnostic `json:"diagnostics,omitempty"`
}
