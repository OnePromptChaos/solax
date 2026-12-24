package acprpc

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"strconv"

	acp "github.com/austiecodes/solax/pkg/acp/v2"
)

const (
	Version                                = "2.0"
	AgentBusy                acp.ErrorCode = -32050
	RuntimesChanged                        = "_solax/runtimes"
	GetRuntimeConfigs                      = "_solax/get_runtime_configs"
	UpdateRuntimeConfig                    = "_solax/update_runtime_config"
	ListDirectories                        = "_solax/list_directories"
	ReadFile                               = "_solax/read_file"
	GitStatus                              = "_solax/git_status"
	GitDiff                                = "_solax/git_diff"
	LSPDefinition                          = "_solax/lsp_definition"
	LSPReferences                          = "_solax/lsp_references"
	LSPImplementation                      = "_solax/lsp_implementation"
	LSPHover                               = "_solax/lsp_hover"
	LSPDocumentSymbols                     = "_solax/lsp_document_symbols"
	LSPDiagnostics                         = "_solax/lsp_diagnostics"
	ReadFilePermissionDenied acp.ErrorCode = -32051
	ReadFileDirectory        acp.ErrorCode = -32052
	MachineKey                             = "solax.dev/machine"
)

type Error acp.Error

func (e *Error) Error() string { return e.Message }

type Message struct {
	JSONRPC string         `json:"jsonrpc"`
	ID      jsontext.Value `json:"id,omitzero"`
	Method  string         `json:"method,omitzero"`
	Params  jsontext.Value `json:"params,omitzero"`
	Result  jsontext.Value `json:"result,omitzero"`
	Err     *Error         `json:"error,omitzero"`
}

func (m Message) Marshal() ([]byte, error) {
	m.JSONRPC = Version
	return json.Marshal(m)
}

func Decode(data []byte) (Message, *Error) {
	invalid := &Error{Code: acp.ErrorCodeInvalidRequest, Message: "Invalid JSON-RPC message"}
	var m Message
	if err := json.Unmarshal(data, &m); err != nil {
		if !jsontext.Value(data).IsValid() {
			return Message{}, &Error{Code: acp.ErrorCodeParseError, Message: "Invalid JSON"}
		}
		return Message{}, invalid
	}
	if m.JSONRPC != Version {
		return Message{}, invalid
	}
	if len(m.ID) > 0 && m.ID.Kind() != '"' {
		if _, err := strconv.ParseInt(string(m.ID), 10, 64); err != nil {
			return Message{}, invalid
		}
	}
	if m.Method != "" {
		if m.Err != nil || m.Result != nil {
			return Message{}, invalid
		}
		if m.Params != nil && m.Params.Kind() != '{' {
			return m, &Error{Code: acp.ErrorCodeInvalidParams, Message: "Expected an object for params"}
		}
	} else if m.ID == nil || m.Params != nil || (m.Result == nil) == (m.Err == nil) {
		return Message{}, invalid
	}
	return m, nil
}

func Request(id int64, method string, params any) (Message, error) {
	p, err := json.Marshal(params)
	if err != nil {
		return Message{}, err
	}
	return Message{ID: strconv.AppendInt(nil, id, 10), Method: method, Params: p}, nil
}

func Notify(method string, params any) ([]byte, error) {
	p, err := json.Marshal(params)
	if err != nil {
		return nil, err
	}
	return Message{Method: method, Params: p}.Marshal()
}

func Reply(id jsontext.Value, result any, rpcErr *Error) ([]byte, error) {
	m := Message{ID: id, Err: rpcErr}
	if id == nil {
		m.ID = jsontext.Value("null")
	}
	if rpcErr == nil {
		raw, err := json.Marshal(result)
		if err != nil {
			return nil, err
		}
		m.Result = raw
	}
	return m.Marshal()
}

func (m Message) ReadResult(id jsontext.Value, target any) error {
	if m.Method != "" || !bytes.Equal(m.ID, id) {
		return fmt.Errorf("unexpected JSON-RPC response ID %s", m.ID)
	}
	if m.Err != nil {
		return m.Err
	}
	if m.Result.Kind() != '{' {
		return fmt.Errorf("expected an ACP result object")
	}
	return json.Unmarshal(m.Result, target)
}
