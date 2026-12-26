package service

import (
	"cmp"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/austiecodes/solax/internal/errs"
	"github.com/austiecodes/solax/internal/server/model"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/protocol"
)

func (s *Service) NewACPSession(ctx context.Context, a model.Actor, setup protocol.ACPSetup) (string, error) {
	if err := requireCaller(a); err != nil {
		return "", err
	}
	if setup.Kind == "" || (setup.Kind != "task" && setup.Kind != "workflow") {
		return "", fmt.Errorf("%w: start a project task or workflow", errs.ErrInvalid)
	}
	d := model.CreateACPDraftParams{OwnerID: a.OwnerID, Kind: setup.Kind, CreatedAt: s.clock(), ActorKind: a.Kind, ActorSessionID: a.SessionID}
	err := s.store.Atomic(ctx, func(tx *model.Queries) error {
		if a.Kind.CanDelegate() {
			parent, err := delegationParent(ctx, tx, a)
			if err != nil {
				return err
			}
			if setup.Resume != "" {
				old, err := tx.GetPublicSession(ctx, a.OwnerID, protocol.PublicSessionID("workflow", setup.Resume))
				if err != nil {
					return err
				}
				if old.ParentID != parent {
					return errs.ErrForbidden
				}
			}
		}
		switch setup.Kind {
		case "task":
			if a.Kind == model.AuthorDelegate && strings.TrimSpace(setup.Project) == "" {
				root, err := tx.GetTask(ctx, a.TaskID)
				if err != nil {
					return err
				}
				setup.Project = root.ProjectID
			}
			t, p, err := resolveTaskTarget(ctx, tx, a, TaskTarget{Bot: setup.Bot, Machine: setup.Machine, Runtime: setup.Runtime}, setup.Project)
			if err != nil {
				return err
			}
			d.TargetKind, d.BotID, d.MachineID, d.Runtime, d.ProjectID = t.Kind, t.Bot.ID, t.Machine.ID, t.Runtime, p.ID
			d.Model, d.Effort = strings.TrimSpace(setup.Model), strings.TrimSpace(setup.Effort)
			d.Object = model.NewIDAt(model.PrefixTask, d.CreatedAt)
		case "workflow":
			if strings.TrimSpace(setup.Model) != "" || strings.TrimSpace(setup.Effort) != "" {
				return fmt.Errorf("%w: workflows do not accept model or effort overrides", errs.ErrInvalid)
			}
			r := protocol.StartWorkflowRequest{Name: setup.WorkflowName, Source: setup.Source, Resume: setup.Resume}
			if err := resolveWorkflow(ctx, tx, a, &r); err != nil {
				return err
			}
			d.WorkflowName, d.Source, d.ResumeFrom, d.ArgsJSON = r.Name, r.Source, r.Resume, string(r.Args)
			d.Object = model.NewIDAt(model.PrefixWorkflow, d.CreatedAt)
		default:
			return fmt.Errorf("%w: unknown session kind %q", errs.ErrInvalid, setup.Kind)
		}
		d.SessionID = protocol.PublicSessionID(d.Kind, d.Object)
		return tx.CreateACPDraft(ctx, d)
	})
	if err != nil {
		return "", err
	}
	return d.SessionID, nil
}

func (s *Service) DiscardACPDraft(ctx context.Context, a model.Actor, sessionID string) error {
	if err := requireCaller(a); err != nil {
		return err
	}
	return s.store.Atomic(ctx, func(tx *model.Queries) error {
		d, err := tx.GetACPDraft(ctx, a.OwnerID, sessionID)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if d.ActorKind != a.Kind || d.ActorSessionID != a.SessionID {
			return errs.ErrForbidden
		}
		return tx.DeleteACPDraft(ctx, a.OwnerID, sessionID)
	})
}

type ACPPrompt struct {
	SessionID      string
	IdempotencyKey string
	Text           string
	Images         []acp.ContentBlockImage
	Blocks         []acp.ContentBlock
	TargetID       string
	Mode           protocol.InputMode
	Args           json.RawMessage `json:"args,omitzero"`
	Preview        bool            `json:"preview,omitzero"`
}

func promptLabel(text string, images []acp.ContentBlockImage) string {
	if s := strings.TrimSpace(text); s != "" {
		return s
	}
	if len(images) == 1 {
		return "[image]"
	}
	if len(images) > 1 {
		return fmt.Sprintf("[%d images]", len(images))
	}
	return ""
}

func promptContent(text string, images []acp.ContentBlockImage) model.PromptBlocks {
	if len(images) == 0 {
		return nil
	}
	blocks := make(model.PromptBlocks, 0, len(images)+1)
	if s := strings.TrimSpace(text); s != "" {
		blocks = append(blocks, acp.ContentBlockText{Text: s})
	}
	for _, img := range images {
		blocks = append(blocks, img)
	}
	return blocks
}

func imageBlocks(images []acp.ContentBlockImage) model.PromptBlocks {
	if len(images) == 0 {
		return nil
	}
	blocks := make(model.PromptBlocks, len(images))
	for i, img := range images {
		blocks[i] = img
	}
	return blocks
}

func (s *Service) PromptACP(ctx context.Context, a model.Actor, p ACPPrompt) (string, error) {
	if err := requireCaller(a); err != nil {
		return "", err
	}
	if strings.TrimSpace(p.Text) == "" && len(p.Images) == 0 || p.SessionID == "" {
		return "", fmt.Errorf("%w: a prompt needs a session and content", errs.ErrInvalid)
	}
	if utf8.RuneCountInString(p.IdempotencyKey) > 255 {
		return "", fmt.Errorf("%w: idempotency key exceeds 255 characters", errs.ErrInvalid)
	}
	if p.IdempotencyKey == "" {
		p.IdempotencyKey = model.NewID(model.PrefixMessage)
	}
	b, err := jsonv2.Marshal(p, jsonv2.Deterministic(true), jsontext.ReorderRawObjects(true))
	if err != nil {
		return "", fmt.Errorf("%w: invalid prompt content", errs.ErrInvalid)
	}
	digest := fmt.Sprintf("%x", sha256.Sum256(b))
	w, err := s.prepareACPWorkflow(ctx, a, p)
	if err != nil {
		return "", err
	}
	var (
		messageID string
		post      afterCommit
	)
	err = s.store.Atomic(ctx, func(tx *model.Queries) error {
		if a.Kind == model.AuthorDelegate {
			if _, err := delegationParent(ctx, tx, a); err != nil {
				return err
			}
		}
		prior, err := tx.GetACPPrompt(ctx, a.OwnerID, p.SessionID, p.IdempotencyKey)
		if err == nil {
			if prior.Digest != digest {
				return fmt.Errorf("%w: this idempotency key identifies a different prompt", errs.ErrConflict)
			}
			messageID = prior.MessageID
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		messageID, err = s.acceptACPPrompt(ctx, tx, a, p, w, &post)
		if err != nil {
			return err
		}
		return tx.SaveACPPrompt(ctx, model.SaveACPPromptParams{
			OwnerID: a.OwnerID, SessionID: p.SessionID, IdempotencyKey: p.IdempotencyKey, Digest: digest,
			MessageID: messageID, Text: promptLabel(p.Text, p.Images), ContentJSON: promptContent(p.Text, p.Images), TargetID: p.TargetID, CreatedAt: s.clock(),
		})
	})
	if err != nil {
		return "", err
	}
	post.run()
	return messageID, nil
}

func (s *Service) prepareACPWorkflow(ctx context.Context, a model.Actor, p ACPPrompt) (model.Workflow, error) {
	d, err := s.store.Read.GetACPDraft(ctx, a.OwnerID, p.SessionID)
	if errors.Is(err, sql.ErrNoRows) {
		return model.Workflow{}, nil
	}
	if err != nil || d.Kind != "workflow" {
		return model.Workflow{}, err
	}
	if d.ActorKind != a.Kind || d.ActorSessionID != a.SessionID {
		return model.Workflow{}, errs.ErrForbidden
	}
	if p.TargetID != "" || p.Mode != "" || len(p.Images) > 0 {
		return model.Workflow{}, fmt.Errorf("%w: a workflow only accepts run arguments", errs.ErrInvalid)
	}
	r := protocol.StartWorkflowRequest{Name: d.WorkflowName, Source: d.Source, Resume: d.ResumeFrom, Args: p.Args, Preview: p.Preview}
	if len(r.Args) == 0 {
		r.Args = json.RawMessage(d.ArgsJSON)
	}
	return s.prepareWorkflow(ctx, a, r, d.Object)
}

func (s *Service) acceptACPPrompt(ctx context.Context, tx *model.Queries, a model.Actor, p ACPPrompt, w model.Workflow, post *afterCommit) (string, error) {
	d, err := tx.ConsumeACPDraft(ctx, a.OwnerID, p.SessionID)
	if err == nil {
		if d.ActorKind != a.Kind || d.ActorSessionID != a.SessionID {
			return "", errs.ErrForbidden
		}
		if d.Kind == "workflow" {
			if w.ID != d.Object {
				return "", errs.ErrConflict
			}
			return model.NewID(model.PrefixMessage), s.startWorkflow(ctx, tx, a, &w, post)
		}
		if p.TargetID != "" || p.Mode != "" || len(p.Args) != 0 || p.Preview {
			return "", fmt.Errorf("%w: a new task only accepts a prompt", errs.ErrInvalid)
		}
		id := model.NewID(model.PrefixInput)
		target := TaskTarget{Machine: d.MachineID, Runtime: d.Runtime}
		if d.TargetKind == protocol.TargetBot {
			target = TaskTarget{Bot: d.BotID}
		}
		j, launched, err := s.dispatch(ctx, tx, a, target, d.ProjectID, p.Text, p.Images, d.Object, id, d.Model, d.Effort)
		if err != nil {
			return "", err
		}
		if j.TargetKind != d.TargetKind || string(j.BotID) != d.BotID || j.MachineID != d.MachineID || j.Runtime != d.Runtime ||
			d.ProjectID != "" && j.ProjectID != d.ProjectID {
			return "", fmt.Errorf("%w: the selected task target changed", errs.ErrConflict)
		}
		post.add(func() { s.dispatched(context.WithoutCancel(ctx), j, launched) })
		return id, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	root, err := tx.GetPublicSession(ctx, a.OwnerID, p.SessionID)
	if err != nil {
		return "", err
	}
	var parent string
	if a.Kind.CanDelegate() {
		if parent, err = delegationParent(ctx, tx, a); err != nil {
			return "", err
		}
	}
	if root.ReadOnly || root.ParentID != parent {
		return "", fmt.Errorf("%w: send the prompt through the parent session", errs.ErrForbidden)
	}
	if root.Kind == "workflow" {
		return "", fmt.Errorf("%w: the workflow run already started", errs.ErrConflict)
	}
	if len(p.Args) != 0 || p.Preview {
		return "", fmt.Errorf("%w: only a new workflow accepts run arguments", errs.ErrInvalid)
	}
	if p.TargetID != "" {
		target, err := tx.GetPublicSession(ctx, a.OwnerID, p.TargetID)
		if err != nil {
			return "", err
		}
		if a.Kind != model.AuthorHuman || target.ReadOnly || target.Kind != "task" || target.ParentID != root.ID {
			return "", fmt.Errorf("%w: only this session's own tasks can receive a direct follow-up", errs.ErrForbidden)
		}
		id := model.NewID(model.PrefixInput)
		_, err = s.followUp(ctx, tx, a, target.ObjectID, p.Text, p.Images, p.Mode, id, post)
		if err != nil {
			return "", err
		}
		return id, nil
	}
	if root.RuntimeID == "" {
		return "", fmt.Errorf("%w: invalid task target", errs.ErrForbidden)
	}
	id := model.NewID(model.PrefixInput)
	j, err := s.followUp(ctx, tx, a, root.ObjectID, p.Text, p.Images, p.Mode, id, post)
	if err == nil && j.ID != root.ObjectID {
		return "", fmt.Errorf("%w: task ID matches another task's number", errs.ErrConflict)
	}
	return id, err
}

func (s *Service) CloseACPRuntime(ctx context.Context, a model.Actor, sessionID string) error {
	if err := requireCaller(a); err != nil {
		return err
	}
	var (
		liveSession, machine string
		post                 afterCommit
	)
	err := s.store.Atomic(ctx, func(tx *model.Queries) error {
		pub, err := tx.GetPublicSession(ctx, a.OwnerID, sessionID)
		if err != nil {
			return err
		}
		if a.Kind.CanDelegate() {
			parent, err := delegationParent(ctx, tx, a)
			if err != nil {
				return err
			}
			if pub.RootID != parent || pub.ID == parent || pub.Kind != "task" {
				return errs.ErrForbidden
			}
		}
		if pub.ReadOnly {
			return errs.ErrForbidden
		}
		if pub.Kind != "task" {
			return fmt.Errorf("%w: only tasks have a runtime", errs.ErrInvalid)
		}
		ses, m, err := lookupSession(ctx, tx, a, pub.RuntimeID)
		if err != nil {
			return err
		}
		if ses.Live {
			liveSession, machine = ses.ID, m.ID
		}
		ses.Live, ses.State, ses.UpdatedAt = false, model.SessionStopped, s.clock()
		ses.Closed = pub.ParentID == ""
		ses.TokenEpoch++
		if err := tx.SaveSession(ctx, model.SaveSessionParams(ses)); err != nil {
			return err
		}
		j, err := tx.GetTask(ctx, pub.ObjectID)
		if err != nil {
			return err
		}
		if !j.State.Terminal() {
			_, err = s.cancelTask(ctx, tx, a, j, &post)
			return err
		}
		if err := tx.RetireSessionInputs(ctx, ses.ID); err != nil {
			return err
		}
		return s.queueSessionInputsFor(ctx, tx, a.OwnerID, ses, &post)
	})
	if err != nil {
		return err
	}
	post.run()
	if liveSession != "" && s.online(machine) {
		return s.closeSession(context.WithoutCancel(ctx), machine, liveSession)
	}
	return nil
}

type acpConfigTarget struct {
	kind      string
	rootID    string
	readOnly  bool
	cancelled bool
	workflow  bool
	machineID string
	runtime   protocol.Kind
	bot       model.Bot
	draft     model.AcpDraft
	session   model.Session
	hasSess   bool
}

func (s *Service) ACPSessionConfig(ctx context.Context, a model.Actor, sessionID string) ([]acp.SessionConfigOption, bool, error) {
	if err := requireCaller(a); err != nil {
		return nil, false, err
	}
	var (
		opts []acp.SessionConfigOption
		ok   bool
	)
	err := s.store.Snapshot(ctx, func(tx *model.Queries) error {
		t, found, err := resolveSessionConfigTarget(ctx, tx, a, sessionID)
		if err != nil || !found {
			return err
		}
		ok = true
		opts = computeSessionConfig(ctx, tx, t, probedModels(ctx, tx, t.machineID, t.runtime))
		return nil
	})
	return opts, ok, err
}

func (s *Service) SetACPSessionConfig(ctx context.Context, a model.Actor, sessionID, configID, value string) ([]acp.SessionConfigOption, error) {
	if err := requireHuman(a); err != nil {
		return nil, err
	}
	if configID != string(protocol.ConfigModel) && configID != string(protocol.ConfigEffort) {
		return nil, fmt.Errorf("%w: unsupported config option %q", errs.ErrInvalid, configID)
	}
	value = strings.TrimSpace(value)

	var (
		live      bool
		idle      bool
		machineID string
		runtimeID string
		effective string
	)
	err := s.store.Snapshot(ctx, func(tx *model.Queries) error {
		t, ok, err := resolveSessionConfigTarget(ctx, tx, a, sessionID)
		if err != nil {
			return err
		}
		if err := checkConfigWritable(t, ok); err != nil {
			return err
		}
		if configID == string(protocol.ConfigModel) {
			effective = cmp.Or(value, t.bot.Model)
		} else {
			effective = cmp.Or(value, t.bot.Effort)
		}
		if t.hasSess {
			live = t.session.Live
			idle = t.session.State != protocol.SessionBusy
			machineID, runtimeID = t.machineID, t.session.ID
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	var (
		daemonOpts []acp.SessionConfigOption
		dropLive   bool
	)
	if live && runtimeID != "" && s.online(machineID) {
		daemonOpts, err = s.setSessionConfig(ctx, machineID, runtimeID, configID, effective)
		switch {
		case err == nil:
		case errors.Is(err, errs.ErrNotFound):
			dropLive = true
		case errors.Is(err, errors.ErrUnsupported):
			if idle {
				if closeErr := s.closeSession(ctx, machineID, runtimeID); closeErr == nil || errors.Is(closeErr, errs.ErrNotFound) {
					dropLive = true
				}
			}
		case errors.Is(err, errs.ErrUnavailable):
		default:
			return nil, err
		}
	}

	var (
		opts    []acp.SessionConfigOption
		rootID  string
		runtime protocol.Kind
		models  []protocol.ModelInfo
	)
	err = s.store.Atomic(ctx, func(tx *model.Queries) error {
		t, ok, err := resolveSessionConfigTarget(ctx, tx, a, sessionID)
		if err != nil {
			return err
		}
		if err := checkConfigWritable(t, ok); err != nil {
			return err
		}
		rootID = t.rootID
		runtime = t.runtime
		models = probedModels(ctx, tx, t.machineID, t.runtime)
		if t.kind == "draft" {
			switch configID {
			case string(protocol.ConfigModel):
				t.draft.Model = value
			case string(protocol.ConfigEffort):
				t.draft.Effort = value
			}
			if err := tx.UpdateACPDraftConfig(ctx, t.draft.Model, t.draft.Effort, a.OwnerID, sessionID); err != nil {
				return err
			}
			opts = computeSessionConfig(ctx, tx, t, models)
			return nil
		}
		if !t.hasSess {
			return fmt.Errorf("%w: session has no runtime record", errs.ErrInvalid)
		}
		switch configID {
		case string(protocol.ConfigModel):
			t.session.Model = value
			t.session.ModelSeq = max(t.session.ModelSeq, t.session.LastSeq)
		case string(protocol.ConfigEffort):
			t.session.Effort = value
			t.session.EffortSeq = max(t.session.EffortSeq, t.session.LastSeq)
		}
		if dropLive {
			t.session.Live = false
			t.session.State = model.SessionStopped
			t.session.TokenEpoch++
		}
		t.session.UpdatedAt = s.clock()
		if err := tx.SaveSession(ctx, model.SaveSessionParams(t.session)); err != nil {
			return err
		}
		opts = computeSessionConfig(ctx, tx, t, models)
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(daemonOpts) > 0 {
		opts = fillEmptyFromRuntime(opts, daemonOpts, runtime, models)
	}
	note := SessionConfigNote{
		SessionID:     sessionID,
		RootID:        rootID,
		ConfigOptions: opts,
	}
	s.publish(ctx, a.OwnerID, Event{Name: SessionConfigUpdate, SessionConfig: &note})
	return opts, nil
}

func checkConfigWritable(t acpConfigTarget, ok bool) error {
	if !ok {
		return fmt.Errorf("%w: session has no configurable runtime", errs.ErrInvalid)
	}
	if t.readOnly || t.workflow {
		return fmt.Errorf("%w: only writable tasks support configuration options", errs.ErrForbidden)
	}
	if t.cancelled {
		return fmt.Errorf("%w: cancelled task cannot change configuration", errs.ErrConflict)
	}
	return nil
}

func resolveSessionConfigTarget(ctx context.Context, tx *model.Queries, a model.Actor, sessionID string) (acpConfigTarget, bool, error) {
	if sessionID == "" {
		return acpConfigTarget{}, false, nil
	}
	if d, err := tx.GetACPDraft(ctx, a.OwnerID, sessionID); err == nil {
		if d.ActorKind != a.Kind || d.ActorSessionID != a.SessionID {
			return acpConfigTarget{}, false, errs.ErrNotFound
		}
		if d.Kind != "task" {
			return acpConfigTarget{}, false, nil
		}
		bot, err := configBot(ctx, tx, d.BotID)
		if errors.Is(err, sql.ErrNoRows) {
			return acpConfigTarget{}, false, nil
		}
		return acpConfigTarget{
			kind: "draft", rootID: sessionID,
			bot: bot, machineID: d.MachineID, runtime: d.Runtime, draft: d,
		}, err == nil, err
	} else if !errors.Is(err, sql.ErrNoRows) {
		return acpConfigTarget{}, false, err
	}
	s, err := tx.GetPublicSession(ctx, a.OwnerID, sessionID)
	if err != nil {
		return acpConfigTarget{}, false, err
	}
	switch s.Kind {
	case "task":
		j, err := tx.GetTask(ctx, s.ObjectID)
		if err != nil {
			return acpConfigTarget{}, false, err
		}
		bot, err := configBot(ctx, tx, string(j.BotID))
		if errors.Is(err, sql.ErrNoRows) {
			return acpConfigTarget{}, false, nil
		}
		if err != nil {
			return acpConfigTarget{}, false, err
		}
		t := acpConfigTarget{
			kind: "task", rootID: s.RootID,
			readOnly:  s.ReadOnly,
			cancelled: j.State == model.TaskCancelled,
			workflow:  j.WorkflowID != "" || j.RequestedBy == model.AuthorWorkflow,
			bot:       bot, machineID: j.MachineID, runtime: j.Runtime,
		}
		if j.SessionID != "" {
			if ses, err := tx.GetSession(ctx, j.SessionID); err == nil {
				t.session, t.hasSess = ses, true
			} else if !errors.Is(err, sql.ErrNoRows) {
				return acpConfigTarget{}, false, err
			}
		}
		return t, true, nil
	default:
		return acpConfigTarget{}, false, nil
	}
}

func configBot(ctx context.Context, tx *model.Queries, id string) (model.Bot, error) {
	if id == "" {
		return model.Bot{}, nil
	}
	return tx.GetBot(ctx, id)
}

func probedModels(ctx context.Context, tx *model.Queries, machineID string, runtime protocol.Kind) []protocol.ModelInfo {
	if machineID == "" || runtime == "" {
		return nil
	}
	m, err := tx.GetMachine(ctx, machineID)
	if err != nil {
		return nil
	}
	for _, pr := range m.Runtimes {
		if pr.Kind == runtime {
			return pr.Models
		}
	}
	return nil
}

func computeSessionConfig(ctx context.Context, tx *model.Queries, t acpConfigTarget, models []protocol.ModelInfo) []acp.SessionConfigOption {
	defModel, defEffort := t.bot.Model, t.bot.Effort
	switch t.kind {
	case "draft":
		return protocol.SessionConfigState{
			Runtime:        t.runtime,
			Models:         models,
			Model:          cmp.Or(t.draft.Model, defModel),
			Effort:         cmp.Or(t.draft.Effort, defEffort),
			DefaultModel:   defModel,
			DefaultEffort:  defEffort,
			ModelOverride:  t.draft.Model != "",
			EffortOverride: t.draft.Effort != "",
		}.Options()
	}
	var rtModel, rtEffort string
	if t.hasSess {
		if row, err := tx.LastSessionEventWithSeq(ctx, t.session.ID, "config_option_update"); err == nil {
			if u, ok := row.Payload.Event.Update.(acp.SessionUpdateConfigOptionUpdate); ok {
				if row.Seq > t.session.ModelSeq {
					rtModel, _ = protocol.ModelOf(u)
				}
				if row.Seq > t.session.EffortSeq {
					rtEffort, _ = protocol.EffortOf(u)
				}
			}
		}
	}
	modelOv, effortOv := t.session.Model, t.session.Effort
	var effModel, effEffort string
	switch {
	case modelOv != "":
		effModel = modelOv
	case t.hasSess && t.session.Live:
		effModel = cmp.Or(rtModel, defModel)
	default:
		effModel = cmp.Or(defModel, rtModel)
	}
	switch {
	case effortOv != "":
		effEffort = effortOv
	case t.hasSess && t.session.Live:
		effEffort = cmp.Or(rtEffort, defEffort)
	default:
		effEffort = cmp.Or(defEffort, rtEffort)
	}
	return protocol.SessionConfigState{
		Runtime:        t.runtime,
		Models:         models,
		Model:          effModel,
		Effort:         effEffort,
		DefaultModel:   defModel,
		DefaultEffort:  defEffort,
		ModelOverride:  modelOv != "",
		EffortOverride: effortOv != "",
	}.Options()
}

func fillEmptyFromRuntime(opts, rt []acp.SessionConfigOption, runtime protocol.Kind, models []protocol.ModelInfo) []acp.SessionConfigOption {
	u := acp.SessionUpdateConfigOptionUpdate{ConfigOptions: rt}
	rtModel, _ := protocol.ModelOf(u)
	rtEffort, _ := protocol.EffortOf(u)
	mVal, mMeta, _, mOK := protocol.ConfigOptionOf(opts, acp.SessionConfigOptionCategoryModel)
	eVal, eMeta, _, eOK := protocol.ConfigOptionOf(opts, acp.SessionConfigOptionCategoryThoughtLevel)
	if !mOK && !eOK {
		return opts
	}
	if mVal == "" && !mMeta.Override && rtModel != "" {
		mVal = rtModel
	}
	if eVal == "" && !eMeta.Override && rtEffort != "" {
		eVal = rtEffort
	}
	return protocol.SessionConfigState{
		Runtime:        runtime,
		Models:         models,
		Model:          mVal,
		Effort:         eVal,
		DefaultModel:   mMeta.Default,
		DefaultEffort:  eMeta.Default,
		ModelOverride:  mMeta.Override,
		EffortOverride: eMeta.Override,
	}.Options()
}
