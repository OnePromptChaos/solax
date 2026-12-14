package desktop

import (
	"context"
	"encoding/base64"
	"encoding/json/v2"
	"errors"
	"path"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/austiecodes/solax/internal/acprpc"
	"github.com/austiecodes/solax/internal/buildinfo"
	"github.com/austiecodes/solax/internal/errs"
	"github.com/austiecodes/solax/internal/server/model"
	"github.com/austiecodes/solax/internal/server/service"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/protocol"
)

type connection struct {
	ctx     context.Context
	stop    context.CancelFunc
	actor   model.Actor
	parent  string
	watch   map[string]uint64
	peer    *acprpc.Peer
	work    sync.WaitGroup
	updates chan change

	mu                             sync.RWMutex
	initialized, extensions, forms bool
	roots                          map[string]*tree
	runtimes                       map[string]route
}

func (c *connection) handle(ctx context.Context, m acprpc.Message) (any, *acprpc.Error) {
	if m.Method == acp.AgentMethodsInitialize {
		return c.initialize(m)
	}
	c.mu.RLock()
	ready := c.initialized
	c.mu.RUnlock()
	if !ready {
		return nil, &acprpc.Error{Code: acp.ErrorCodeInvalidRequest, Message: "Expected initialize"}
	}
	switch m.Method {
	case acp.AgentMethodsSessionList:
		if m.Params == nil {
			m.Params = []byte("{}")
		}
		req, err := acp.Decode[acp.ListSessionsRequest](m.Params)
		if err != nil {
			return nil, invalid("Invalid session/list parameters")
		}
		res, err := listSessionRoots(ctx, c.actor.OwnerID, c.parent, req)
		return res, rpcError("", err)
	case acp.AgentMethodsSessionNew:
		req, err := acp.Decode[acp.NewSessionRequest](m.Params)
		if err != nil || !path.IsAbs(string(req.Cwd)) || len(req.AdditionalDirectories)+len(req.MCPServers)+len(req.ConfigOptions) != 0 || req.SystemPrompt != nil {
			return nil, invalid("Expected an absolute cwd without workspace or configuration overrides")
		}
		var setup protocol.ACPSetup
		if !extension(req.Meta, protocol.ACPSetupKey, &setup) {
			return nil, invalid("Invalid session setup")
		}
		id, err := service.NewACPSession(ctx, c.actor, setup)
		if err != nil {
			return nil, rpcError("", err)
		}
		return c.open(ctx, id, false, true)
	case acp.AgentMethodsSessionResume:
		req, err := acp.Decode[acp.ResumeSessionRequest](m.Params)
		if err != nil || req.SessionID == "" || !path.IsAbs(string(req.Cwd)) || len(req.AdditionalDirectories)+len(req.MCPServers)+len(req.ConfigOptions) != 0 || req.SystemPrompt != nil {
			return nil, invalid("Invalid session/resume parameters")
		}
		if _, ok := req.ReplayFrom.(acp.ReplayFromStart); req.ReplayFrom != nil && !ok {
			return nil, invalid("Unsupported replayFrom")
		}
		return c.open(ctx, string(req.SessionID), req.ReplayFrom != nil, false)
	case acp.AgentMethodsSessionStatus:
		req, err := acp.Decode[acp.SessionStatusRequest](m.Params)
		if err != nil || req.SessionID == "" {
			return nil, invalid("Invalid sessionId")
		}
		return c.status(ctx, string(req.SessionID))
	case acp.AgentMethodsSessionOptions:
		req, err := acp.Decode[acp.SessionOptionsRequest](m.Params)
		if err != nil || !path.IsAbs(string(req.Cwd)) || len(req.AdditionalDirectories) != 0 {
			return nil, invalid("Invalid session/options parameters")
		}
		var id string
		if req.SessionID != nil {
			id = string(*req.SessionID)
			if id == "" {
				return nil, invalid("Invalid sessionId")
			}
		}
		return c.options(ctx, id)
	case acp.AgentMethodsSessionSetConfigOption:
		req, err := acp.Decode[acp.SetSessionConfigOptionRequest](m.Params)
		opt, ok := req.(acp.SetSessionConfigOptionRequestID)
		if err != nil || !ok || opt.SessionID == "" || opt.ConfigID == "" || opt.Value == "" {
			return nil, invalid("Invalid session/set_config_option parameters")
		}
		return c.setConfigOption(ctx, string(opt.SessionID), string(opt.ConfigID), string(opt.Value))
	case acp.AgentMethodsSessionSetTitle:
		req, err := acp.Decode[acp.SetSessionTitleRequest](m.Params)
		if err != nil || req.SessionID == "" {
			return nil, invalid("Invalid session title")
		}
		return c.rename(ctx, string(req.SessionID), req.Title)
	case acp.AgentMethodsSessionPrompt:
		req, err := acp.Decode[acp.PromptRequest](m.Params)
		if err != nil || req.SessionID == "" || len(req.Prompt) == 0 {
			return nil, invalid("Invalid prompt")
		}
		in := service.ACPPrompt{SessionID: string(req.SessionID), Blocks: req.Prompt}
		if req.IdempotencyKey != nil {
			in.IdempotencyKey = string(*req.IdempotencyKey)
			if in.IdempotencyKey == "" || utf8.RuneCountInString(in.IdempotencyKey) > 255 {
				return nil, invalid("Invalid idempotencyKey")
			}
		}
		var target protocol.ACPTarget
		if !extension(req.Meta, protocol.ACPTargetKey, &target) {
			return nil, invalid("Invalid prompt target")
		}
		in.TargetID, in.Mode, in.Args, in.Preview = target.SessionID, target.Mode, target.Args, target.Preview
		var text strings.Builder
		for _, block := range req.Prompt {
			switch b := block.(type) {
			case acp.ContentBlockText:
				text.WriteString(b.Text)
			case acp.ContentBlockResourceLink:
				text.WriteString("[" + b.Name + "](" + b.URI + ")")
			case acp.ContentBlockImage:
				if !validImageBlock(b) {
					return nil, invalid("Invalid image content block")
				}
				in.Images = append(in.Images, b)
			default:
				return nil, invalid("Expected text, resource_link, or image")
			}
		}
		in.Text = text.String()
		return c.prompt(ctx, in)
	case acp.AgentMethodsSessionClose:
		req, err := acp.Decode[acp.CloseSessionRequest](m.Params)
		if err != nil || req.SessionID == "" {
			return nil, invalid("Invalid sessionId")
		}
		return c.closeRoot(ctx, string(req.SessionID))
	case acp.AgentMethodsSessionCancel:
		return nil, &acprpc.Error{Code: acp.ErrorCodeInvalidRequest, Message: "session/cancel must be a notification"}
	default:
		return nil, &acprpc.Error{Code: acp.ErrorCodeMethodNotFound, Message: "Unknown method"}
	}
}

func extension(meta acp.Meta, key string, out any) bool {
	v, ok := meta[key]
	return !ok || v.Kind() == '{' && json.Unmarshal(v, out, json.RejectUnknownMembers(true)) == nil
}

func (c *connection) initialize(m acprpc.Message) (any, *acprpc.Error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.initialized {
		return nil, &acprpc.Error{Code: acp.ErrorCodeInvalidRequest, Message: "Already initialized"}
	}
	req, err := acp.Decode[acp.InitializeRequest](m.Params)
	if err != nil || req.Info.Name == "" {
		return nil, invalid("Invalid initialize parameters")
	}
	if req.ProtocolVersion != acp.CurrentProtocolVersion {
		data, _ := acp.NewErrorData(acp.UnsupportedProtocolVersionErrorData{Requested: req.ProtocolVersion, Supported: []acp.ProtocolVersion{acp.CurrentProtocolVersion}})
		return nil, &acprpc.Error{Code: acp.ErrorCodeValue32022, Message: "Unsupported protocol version", Data: data}
	}
	res := acp.InitializeResponse{
		ProtocolVersion: acp.CurrentProtocolVersion, Info: acp.Implementation{Name: "solax", Version: buildinfo.Effective()},
		Capabilities: &acp.AgentCapabilities{Session: &acp.SessionCapabilities{
			Prompt:  &acp.PromptCapabilities{Image: &acp.PromptImageCapabilities{}},
			Status:  &acp.SessionStatusCapabilities{},
			Title:   &acp.SessionTitleCapabilities{},
			Options: &acp.SessionOptionsCapabilities{},
		}},
	}

	if caps := req.Capabilities; caps != nil {
		ext, ok, err := caps.Meta.Get[protocol.ACPDesktop](protocol.ACPDesktopKey)
		if err != nil || ok && ext.Version != protocol.ACPDesktopVersion {
			return nil, invalid("Unsupported Solax ACP extension version")
		}
		c.extensions = ok
		c.forms = caps.Elicitation != nil && caps.Elicitation.Form != nil
		if c.extensions && ext.Watch {
			if c.parent != "" {
				return nil, invalid("Watch requires a client token")
			}
			rows, err := model.Read.SnapshotPublicWatermarks(c.ctx, c.actor.OwnerID)
			if err != nil {
				return nil, rpcError("", err)
			}
			c.watch = make(map[string]uint64, len(rows))
			for _, row := range rows {
				c.watch[row.SessionID] = uint64(row.High)
			}
		}
	}
	if c.parent != "" {
		res.Capabilities.Session.Title = nil
	}
	_ = res.Capabilities.Meta.Set(protocol.ACPDesktopKey, protocol.ACPDesktop{Version: protocol.ACPDesktopVersion, Watch: c.watch != nil})
	c.initialized = true
	return res, nil
}

func invalid(msg string) *acprpc.Error {
	return &acprpc.Error{Code: acp.ErrorCodeInvalidParams, Message: msg}
}

func validImageBlock(img acp.ContentBlockImage) bool {
	mime := string(img.MIMEType)
	if !strings.HasPrefix(mime, "image/") || len(mime) <= len("image/") || strings.ContainsAny(mime, " \t\r\n") {
		return false
	}
	if img.Data == "" {
		return false
	}
	raw, err := base64.StdEncoding.DecodeString(img.Data)
	return err == nil && len(raw) > 0
}

func rpcError(id string, err error) *acprpc.Error {
	switch {
	case err == nil:
		return nil
	case errors.Is(model.DBError(err), errs.ErrNotFound), errors.Is(err, errs.ErrForbidden):
		data, _ := acp.NewErrorData(acp.SessionNotFoundErrorData{SessionID: acp.SessionID(id)})
		return &acprpc.Error{Code: acp.ErrorCodeResourceNotFound, Message: "Unknown session or target", Data: data}
	case errors.Is(err, errs.ErrInvalid), errors.Is(err, errs.ErrConflict):
		return invalid(err.Error())
	case errors.Is(err, errs.ErrUnavailable):
		return &acprpc.Error{Code: acprpc.AgentBusy, Message: "Agent unavailable"}
	case errors.Is(err, context.Canceled):
		return &acprpc.Error{Code: acp.ErrorCodeRequestCancelled, Message: "Request cancelled"}
	default:
		return &acprpc.Error{Code: acp.ErrorCodeInternalError, Message: "Session operation failed"}
	}
}
