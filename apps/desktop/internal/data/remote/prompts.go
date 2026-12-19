package remote

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"

	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/client"
	"github.com/austiecodes/solax/pkg/protocol"
)

type submission struct {
	key    acp.IdempotencyKey
	root   string
	body   string
	target protocol.ACPTarget
	setup  protocol.ACPSetup
}

func (s *State) withRoot(root string, done func(error), run func()) {
	s.resume(root, false, func(err error) {
		if err == nil {
			run()
		} else if done != nil {
			done(err)
		}
	})
}

func newSession(ctx context.Context, wire *client.ACP, setup protocol.ACPSetup) (acp.NewSessionResponse, error) {
	req := acp.NewSessionRequest{Cwd: "/"}
	if err := req.Meta.Set(protocol.ACPSetupKey, setup); err != nil {
		return acp.NewSessionResponse{}, err
	}
	out, err := wire.New(ctx, req)
	if err == nil && out.SessionID == "" {
		err = errors.New("missing ACP session ID")
	}
	return out, err
}

func (s *State) register(out acp.NewSessionResponse) {
	id := string(out.SessionID)
	s.link.roots[id] = &attachment{}
	if obj, ok, _ := out.Meta.Get[protocol.ACPObject](protocol.ACPObjectKey); ok {
		s.data.bind(id, obj)
	}
	ses := s.addSession(id)
	ses.requested, ses.loaded = true, true
	if len(out.ConfigOptions) > 0 {
		ses.applyConfigOptions(out.ConfigOptions)
	}
}

func (s *State) draft(id string, next submission) *submission {
	if d := s.data.drafts[id]; d != nil && d.body == next.body && d.setup == next.setup &&
		(next.root == "" || d.root == next.root) && d.target.SessionID == next.target.SessionID &&
		d.target.Mode == next.target.Mode && bytes.Equal(d.target.Args, next.target.Args) {
		return d
	}
	next.key = acp.IdempotencyKey(rand.Text())
	next.target.Args = bytes.Clone(next.target.Args)
	s.data.drafts[id] = &next
	return &next
}

func (s *State) prompt(id string, d *submission, created func(protocol.Workflow), done func(error)) {
	s.withRoot(d.root, done, func() {
		req := acp.PromptRequest{
			SessionID:      acp.SessionID(d.root),
			IdempotencyKey: &d.key,
			Prompt:         []acp.ContentBlock{acp.ContentBlockText{Text: d.body}},
		}
		s.rpc(func(ctx context.Context, wire *client.ACP) (func(), error) {
			if err := req.Meta.Set(protocol.ACPTargetKey, d.target); err != nil {
				return nil, err
			}
			out, err := wire.Prompt(ctx, req)
			if err != nil {
				return nil, err
			}
			if out.MessageID == "" {
				return nil, errors.New("missing ACP prompt message ID")
			}
			result, _, err := out.Meta.Get[protocol.ACPResult](protocol.ACPResultKey)
			if err != nil {
				return nil, err
			}
			if created != nil && result.Workflow == nil {
				return nil, errors.New("missing workflow in ACP prompt result")
			}
			return func() {
				if s.data.drafts[id] == d {
					delete(s.data.drafts, id)
				}
				if result.Task != nil {
					s.UpsertTask(*result.Task)
				}
				if result.Workflow != nil && created != nil {
					s.UpsertWorkflow(*result.Workflow)
					created(*result.Workflow)
				}
			}, nil
		}, done)
	})
}

func (s *State) SendChat(ch protocol.Chat, body string, done func(error)) {
	if ch.ID == "" && s.client != nil {
		s.rpc(func(ctx context.Context, wire *client.ACP) (func(), error) {
			chat, err := wire.DefaultChat(ctx)
			if err == nil && chat.ID == "" {
				err = errors.New("missing default chat")
			}
			return func() {
				s.UpsertChat(chat)
				s.SendChat(chat, body, done)
			}, err
		}, func(err error) {
			if err != nil {
				done(err)
			}
		})
		return
	}
	id := s.publicID("chat", ch.ID)
	s.prompt(id, s.draft(id, submission{root: id, body: body}), nil, done)
}

func (s *State) SendTask(j protocol.Task, body string, done func(error)) {
	access := s.TaskAccess(j)
	if !access.CanPrompt {
		err := errors.New("this task does not accept user input")
		s.fail(err)
		done(err)
		return
	}
	id := s.publicID("task", j.ID)
	target := protocol.ACPTarget{}
	if s.taskRoot(j) != id {
		target.SessionID = id
	}
	s.prompt(id, s.draft(id, submission{root: s.taskRoot(j), body: body, target: target}), nil, done)
}

func (s *State) StartWorkflow(r protocol.StartWorkflowRequest, created func(protocol.Workflow), done func(error)) {
	id := "workflow:" + r.Name + ":" + r.Resume
	setup := protocol.ACPSetup{Kind: "workflow", WorkflowName: r.Name, Resume: r.Resume, Source: r.Source}
	d := s.draft(id, submission{body: "Run workflow", target: protocol.ACPTarget{Args: r.Args}, setup: setup})
	if d.root != "" {
		s.prompt(id, d, created, done)
		return
	}
	s.rpc(func(ctx context.Context, wire *client.ACP) (func(), error) {
		out, err := newSession(ctx, wire, setup)
		return func() {
			d.root = string(out.SessionID)
			s.register(out)
			s.prompt(id, d, created, done)
		}, err
	}, func(err error) {
		if err != nil {
			done(err)
		}
	})
}

func (s *State) interrupt(id, root string, done func(error)) {
	s.withRoot(root, done, func() {
		if id != root && !s.link.cancel[id] {
			err := errors.New("the parent does not allow cancellation of this session")
			s.fail(err)
			if done != nil {
				done(err)
			}
			return
		}
		s.rpc(func(_ context.Context, wire *client.ACP) (func(), error) {
			return nil, wire.Cancel(acp.SessionID(id))
		}, done)
	})
}

func (s *State) InterruptChat(ch protocol.Chat, done func(error)) {
	id := s.publicID("chat", ch.ID)
	s.interrupt(id, id, done)
}

func (s *State) InterruptTask(j protocol.Task, done func(error)) {
	s.interrupt(s.publicID("task", j.ID), s.taskRoot(j), done)
}

func (s *State) CancelWorkflow(w protocol.Workflow) {
	s.interrupt(s.publicID("workflow", w.ID), s.workflowRoot(w), nil)
}

func (s *State) SetChatConfig(ch protocol.Chat, configID acp.SessionConfigID, value string, done func(error)) {
	if ch.ID == "" && s.client != nil {
		s.rpc(func(ctx context.Context, wire *client.ACP) (func(), error) {
			chat, err := wire.DefaultChat(ctx)
			if err == nil && chat.ID == "" {
				err = errors.New("missing default chat")
			}
			return func() {
				s.UpsertChat(chat)
				s.SetChatConfig(chat, configID, value, done)
			}, err
		}, func(err error) {
			if err != nil && done != nil {
				done(err)
			}
		})
		return
	}
	if !s.CanConfigureChat(ch) {
		err := errors.New("this chat does not support per-session configuration")
		if done != nil {
			done(err)
		}
		return
	}
	s.setSessionConfig(s.publicID("chat", ch.ID), configID, value, done)
}

func (s *State) SetTaskConfig(j protocol.Task, configID acp.SessionConfigID, value string, done func(error)) {
	if !s.CanConfigureTask(j) {
		err := errors.New("this task does not support per-session configuration")
		if done != nil {
			done(err)
		}
		return
	}
	s.setSessionConfig(s.publicID("task", j.ID), configID, value, done)
}

func (s *State) setSessionConfig(id string, configID acp.SessionConfigID, value string, done func(error)) {
	req := acp.SetSessionConfigOptionRequestID{
		SessionID: acp.SessionID(id),
		ConfigID:  configID,
		Value:     acp.SessionConfigValueID(value),
	}
	s.rpc(func(ctx context.Context, wire *client.ACP) (func(), error) {
		out, err := wire.SetConfigOption(ctx, req)
		if err != nil {
			return nil, err
		}
		return func() {
			ses := s.data.sessions[id]
			if ses == nil {
				ses = s.addSession(id)
			}
			ses.applyConfigOptions(out.ConfigOptions)
		}, nil
	}, done)
}

func (s *State) CloseSession(kind, objectID string) {
	id := s.publicID(kind, objectID)
	if obj := s.data.objects[id]; obj.ReadOnly || obj.ParentID != "" {
		s.fail(errors.New("only a writable root session can be closed"))
		return
	}
	s.withRoot(id, nil, func() {
		s.rpc(func(ctx context.Context, wire *client.ACP) (func(), error) {
			err := wire.CloseSession(ctx, acp.SessionID(id))
			return func() {
				delete(s.link.roots, id)
				if kind == "chat" {
					s.setChatBusy(objectID, false)
				}
				for sub, obj := range s.data.objects {
					if obj.RootID == id {
						delete(s.link.cancel, sub)
						if ses := s.data.sessions[sub]; ses != nil {
							e := protocol.NewEvent("", protocol.Cancelled(nil))
							e.SessionID = acp.SessionID(sub)
							ses.add(e)
							ses.inputs = nil
							ses.inputsGen++
							ses.queue.dirty = true
						}
					}
				}
			}, err
		}, nil)
	})
}
