package remote

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"slices"
	"strings"

	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/client"
	"github.com/austiecodes/solax/pkg/protocol"
)

type submission struct {
	key     acp.IdempotencyKey
	root    string
	body    string
	images  []acp.ContentBlockImage
	target  protocol.ACPTarget
	setup   protocol.ACPSetup
	sending bool
}

func sameImages(a, b []acp.ContentBlockImage) bool {
	return slices.EqualFunc(a, b, func(x, y acp.ContentBlockImage) bool {
		return x.MIMEType == y.MIMEType && x.Data == y.Data
	})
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
	if d := s.data.drafts[id]; d != nil && d.body == next.body && sameImages(d.images, next.images) && d.setup == next.setup &&
		(next.root == "" || d.root == next.root) && d.target.SessionID == next.target.SessionID &&
		d.target.Mode == next.target.Mode && bytes.Equal(d.target.Args, next.target.Args) {
		return d
	}
	next.key = acp.IdempotencyKey(rand.Text())
	next.images = slices.Clone(next.images)
	next.target.Args = bytes.Clone(next.target.Args)
	s.data.drafts[id] = &next
	return &next
}

func (s *State) prompt(id string, d *submission, created func(protocol.ACPResult), done func(error)) {
	s.withRoot(d.root, done, func() {
		obj := s.data.objects[d.root]
		req := protocol.Prompt(d.body, "", d.images...)
		req.SessionID = acp.SessionID(d.root)
		req.IdempotencyKey = &d.key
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
			if d.setup.Kind == "workflow" && result.Workflow == nil {
				return nil, errors.New("missing workflow in ACP prompt result")
			}
			if d.setup.Kind == "task" {
				j := result.Task
				if j == nil || j.ID == "" || j.SessionID == "" {
					return nil, errors.New("missing task in ACP prompt result")
				}
				targetMatch := (d.setup.Bot != "" && j.BotID == d.setup.Bot) ||
					(d.setup.Runtime != "" && j.TargetKind == protocol.TargetDirect && j.Runtime == d.setup.Runtime)
				if j.ID != obj.ID || !targetMatch || j.ProjectID != d.setup.Project || !userTaskRoot(*j) {
					return nil, errors.New("the task does not match the project session")
				}
			}
			return func() {
				if s.data.drafts[id] == d {
					delete(s.data.drafts, id)
				}
				if result.Task != nil {
					s.UpsertTask(*result.Task)
				}
				if result.Workflow != nil && d.setup.Kind == "workflow" {
					s.UpsertWorkflow(*result.Workflow)
				}
				if created != nil {
					created(result)
				}
			}, nil
		}, done)
	})
}

func (s *State) SendTask(j protocol.Task, body string, images []acp.ContentBlockImage, done func(error)) {
	access := s.TaskAccess(j)
	if !access.CanPrompt {
		err := errors.New("this task does not accept user input")
		s.fail(err)
		done(err)
		return
	}
	if strings.TrimSpace(body) == "" && len(images) > 0 {
		body = ""
	}
	id := s.publicID("task", j.ID)
	target := protocol.ACPTarget{}
	root := s.taskRoot(j)
	if root != id {
		target.SessionID = id
	}
	s.prompt(id, s.draft(id, submission{root: root, body: body, images: images, target: target}), nil, done)
}

type SessionTarget struct {
	BotID   string
	Runtime protocol.Kind
	Model   string
	Effort  string
}

func (s *State) StartProjectSession(projectID string, target SessionTarget, body string, images []acp.ContentBlockImage, done func(protocol.Task, error)) {
	projectID = strings.TrimSpace(projectID)
	target.BotID = strings.TrimSpace(target.BotID)
	target.Runtime = protocol.Kind(strings.TrimSpace(string(target.Runtime)))
	target.Model = strings.TrimSpace(target.Model)
	target.Effort = strings.TrimSpace(target.Effort)
	hasBot, hasRuntime := target.BotID != "", target.Runtime != ""
	hasBody := strings.TrimSpace(body) != ""
	if projectID == "" || hasBot == hasRuntime || (!hasBody && len(images) == 0) {
		err := errors.New("select a project and a runtime or bot and enter a message")
		s.fail(err)
		done(protocol.Task{}, err)
		return
	}
	if !hasBody && len(images) > 0 {
		body = ""
	}
	targetKey := "runtime:" + string(target.Runtime)
	if hasBot {
		targetKey = "bot:" + target.BotID
	}
	id := "project:" + projectID + ":" + targetKey
	if pending := s.data.drafts[id]; pending != nil && pending.sending {
		done(protocol.Task{}, errors.New("this project session is already starting"))
		return
	}
	setup := protocol.ACPSetup{
		Kind:    "task",
		Project: projectID,
		Bot:     target.BotID,
		Runtime: target.Runtime,
		Model:   target.Model,
		Effort:  target.Effort,
	}
	d := s.draft(id, submission{body: body, images: images, setup: setup})
	d.sending = true
	var task protocol.Task
	s.start(id, d, func(result protocol.ACPResult) {
		task = *result.Task
	}, func(err error) {
		d.sending = false
		done(task, err)
	})
}

func (s *State) StartWorkflow(r protocol.StartWorkflowRequest, created func(protocol.Workflow), done func(error)) {
	id := "workflow:" + r.Name + ":" + r.Resume
	setup := protocol.ACPSetup{Kind: "workflow", WorkflowName: r.Name, Resume: r.Resume, Source: r.Source}
	d := s.draft(id, submission{body: "Run workflow", target: protocol.ACPTarget{Args: r.Args}, setup: setup})
	s.start(id, d, func(result protocol.ACPResult) {
		if created != nil {
			created(*result.Workflow)
		}
	}, done)
}

func (s *State) start(id string, d *submission, created func(protocol.ACPResult), done func(error)) {
	if d.root != "" {
		s.prompt(id, d, created, done)
		return
	}
	s.rpc(func(ctx context.Context, wire *client.ACP) (func(), error) {
		out, err := wire.CreateSession(ctx, d.setup)
		if err == nil && d.setup.Kind == "task" {
			obj, ok, parseErr := out.Meta.Get[protocol.ACPObject](protocol.ACPObjectKey)
			if parseErr != nil || !ok || obj.Kind != "task" || obj.ID == "" || obj.RootID != string(out.SessionID) ||
				obj.ParentID != "" || obj.ReadOnly || obj.ProjectID != d.setup.Project {
				return nil, errors.New("invalid project session in ACP session result")
			}
		}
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
		if s.readOnlySession(id) || s.readOnlySession(root) || id != root && !s.link.cancel[id] {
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

func (s *State) InterruptTask(j protocol.Task, done func(error)) {
	s.interrupt(s.publicID("task", j.ID), s.taskRoot(j), done)
}

func (s *State) CancelWorkflow(w protocol.Workflow) {
	s.interrupt(s.publicID("workflow", w.ID), s.workflowRoot(w), nil)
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
	if obj := s.data.objects[id]; s.readOnlySession(id) || obj.ParentID != "" {
		s.fail(errors.New("only a writable root session can be closed"))
		return
	}
	s.withRoot(id, nil, func() {
		s.rpc(func(ctx context.Context, wire *client.ACP) (func(), error) {
			err := wire.CloseSession(ctx, acp.SessionID(id))
			return func() {
				delete(s.link.roots, id)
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
