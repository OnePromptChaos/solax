package daemonrpc

import (
	"fmt"
	"path/filepath"
	"strings"

	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/protocol"
)

const startKey = "solax.dev/session"

func MachinePath(machine protocol.MachineInfo, path string) string {
	if path == "~" || strings.HasPrefix(path, "~/") {
		if !filepath.IsAbs(machine.Home) {
			return ""
		}
		return filepath.Join(machine.Home, path[1:])
	}
	return path
}

func StartRequest(machine protocol.MachineInfo, start protocol.SessionStart) (string, any, error) {
	var dir string
	switch start.Workspace.Kind {
	case protocol.WorkspaceManaged:
		dir = filepath.Join(machine.DataDir, "projects", start.Workspace.Name)
	case protocol.WorkspaceLocal:
		dir = MachinePath(machine, start.Workspace.Path)
	}
	if !filepath.IsAbs(dir) {
		return "", nil, fmt.Errorf("missing absolute working directory for session %s", start.SessionID)
	}
	var instructions *acp.SystemPrompt
	if start.Instructions != "" {
		instructions = &acp.SystemPrompt{Mode: acp.SystemPromptModeAppend, Content: []acp.ContentBlock{acp.ContentBlockText{Text: start.Instructions}}}
	}
	var opts []acp.InitialSessionConfigOption
	if start.Model != "" {
		opts = append(opts, acp.InitialSessionConfigOptionID{ConfigID: "model", Value: acp.SessionConfigValueID(start.Model)})
	}
	if start.Effort != "" {
		opts = append(opts, acp.InitialSessionConfigOptionID{ConfigID: "effort", Value: acp.SessionConfigValueID(start.Effort)})
	}
	id := acp.SessionID(start.SessionID)
	if start.Resume != nil {
		start.SessionID = ""
	}
	start.Workspace.Path = ""
	var meta acp.Meta
	if err := meta.Set(startKey, start); err != nil {
		return "", nil, err
	}
	if start.Resume != nil {
		return acp.AgentMethodsSessionResume, acp.ResumeSessionRequest{SessionID: id, Cwd: acp.AbsolutePath(dir), SystemPrompt: instructions, ConfigOptions: opts, Meta: meta}, nil
	}
	return acp.AgentMethodsSessionNew, acp.NewSessionRequest{Cwd: acp.AbsolutePath(dir), SystemPrompt: instructions, ConfigOptions: opts, Meta: meta}, nil
}

func ParseStart(req acp.NewSessionRequest, id acp.SessionID) (protocol.SessionStart, error) {
	start, ok, err := req.Meta.Get[protocol.SessionStart](startKey)
	if err != nil || !ok || start.Runtime == "" || !filepath.IsAbs(string(req.Cwd)) {
		return start, fmt.Errorf("missing session configuration or absolute cwd")
	}
	hasBot := start.Bot != "" || start.BotID != ""
	if start.TargetKind == "" {
		start.TargetKind = protocol.TargetDirect
		if hasBot {
			start.TargetKind = protocol.TargetBot
		}
	}
	switch start.TargetKind {
	case protocol.TargetBot:
		if !hasBot {
			return start, fmt.Errorf("a bot name or ID is required")
		}
	case protocol.TargetDirect:
		if hasBot {
			return start, fmt.Errorf("a direct session cannot specify a bot")
		}
	default:
		return start, fmt.Errorf("unknown target kind %q", start.TargetKind)
	}
	if len(req.MCPServers) > 0 || len(req.AdditionalDirectories) > 0 {
		return start, fmt.Errorf("unsupported session resources")
	}
	if id != "" {
		start.SessionID = string(id)
	} else if start.Resume != nil || start.SessionID == "" {
		return start, fmt.Errorf("expected a new session ID")
	}
	if start.Workspace.Kind == protocol.WorkspaceLocal {
		start.Workspace.Path = string(req.Cwd)
	}
	if p := req.SystemPrompt; p != nil {
		if p.Mode != acp.SystemPromptModeAppend {
			return start, fmt.Errorf("unsupported system prompt mode")
		}
		for _, block := range p.Content {
			if _, ok := block.(acp.ContentBlockText); !ok {
				return start, fmt.Errorf("expected text instructions")
			}
		}
		start.Instructions = protocol.Text(p.Content)
	}
	seen := map[acp.SessionConfigID]bool{}
	for _, o := range req.ConfigOptions {
		var key acp.SessionConfigID
		switch opt := o.(type) {
		case acp.InitialSessionConfigOptionID:
			key = opt.ConfigID
			switch key {
			case "model":
				start.Model = string(opt.Value)
			case "effort":
				start.Effort = string(opt.Value)
			}
		case acp.InitialSessionConfigOptionBoolean:
			key = opt.ConfigID
		case acp.InitialSessionConfigOptionCustom:
			key = opt.ConfigID
		}
		if key == "" || seen[key] {
			return start, fmt.Errorf("invalid or repeated config option %q", key)
		}
		seen[key] = true
	}
	return start, nil
}
