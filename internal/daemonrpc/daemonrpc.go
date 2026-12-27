package daemonrpc

import acp "github.com/austiecodes/solax/pkg/acp/v2"

const (
	RuntimesChanged                        = "_solax/runtimes"
	GetRuntimeConfigs                      = "_solax/get_runtime_configs"
	UpdateRuntimeConfig                    = "_solax/update_runtime_config"
	ListDirectories                        = "_solax/list_directories"
	ListWorkspaceFiles                     = "_solax/list_workspace_files"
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
