package service

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/austiecodes/solax/internal/errs"
	"github.com/austiecodes/solax/internal/server/model"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/protocol"
)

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
		live          bool
		idle          bool
		machineID     string
		runtimeID     string
		effective     string
		syncEffort    bool
		reconciledEff string
	)
	err := s.store.Snapshot(ctx, func(tx *model.Queries) error {
		live, idle, machineID, runtimeID = false, false, "", ""
		effective, syncEffort, reconciledEff = "", false, ""
		t, ok, err := resolveSessionConfigTarget(ctx, tx, a, sessionID)
		if err != nil {
			return err
		}
		if err := checkConfigWritable(t, ok); err != nil {
			return err
		}
		models := probedModels(ctx, tx, t.machineID, t.runtime)
		if configID == string(protocol.ConfigModel) {
			effective = cmp.Or(value, t.bot.Model)
			curModel, curEff := resolveEffectiveConfig(ctx, tx, t)
			prevEff, _ := protocol.ReconcileEffort(models, curModel, curEff)
			nextEff, _ := protocol.ReconcileEffort(models, effective, curEff)
			if nextEff != prevEff {
				syncEffort = true
				reconciledEff = nextEff
			}
		} else {
			curModel, _ := resolveEffectiveConfig(ctx, tx, t)
			effective = cmp.Or(value, t.bot.Effort)
			if effective != "" {
				effective, _ = protocol.ReconcileEffort(models, curModel, effective)
			}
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
			if syncEffort {
				effortOpts, effErr := s.setSessionConfig(ctx, machineID, runtimeID, string(protocol.ConfigEffort), reconciledEff)
				switch {
				case effErr == nil:
					if len(effortOpts) > 0 {
						if _, _, _, hasModel := protocol.ConfigOptionOf(effortOpts, acp.SessionConfigOptionCategoryModel); hasModel {
							daemonOpts = effortOpts
						} else {
							daemonOpts = protocol.MergeConfigOptions(daemonOpts, effortOpts)
						}
					}
				case errors.Is(effErr, errs.ErrNotFound):
					dropLive = true
				case errors.Is(effErr, errs.ErrUnavailable):
				default:
					if idle {
						if closeErr := s.closeSession(ctx, machineID, runtimeID); closeErr == nil || errors.Is(closeErr, errs.ErrNotFound) {
							dropLive = true
						}
					}
				}
			}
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
				if t.draft.Effort != "" {
					effModel := cmp.Or(value, t.bot.Model)
					if nextEff, changed := reconcileOverrideEffort(models, effModel, t.bot.Effort, t.draft.Effort); changed {
						t.draft.Effort = nextEff
					}
				}
			case string(protocol.ConfigEffort):
				stored := value
				if stored != "" {
					effModel := cmp.Or(t.draft.Model, t.bot.Model)
					stored, _ = reconcileOverrideEffort(models, effModel, t.bot.Effort, stored)
				}
				t.draft.Effort = stored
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
			effModel := cmp.Or(value, t.bot.Model)
			_, curEff := resolveEffectiveConfig(ctx, tx, t)
			t.session.Model = value
			t.session.ModelSeq = max(t.session.ModelSeq, t.session.LastSeq)
			if t.session.Effort != "" {
				if nextEff, changed := reconcileOverrideEffort(models, effModel, t.bot.Effort, t.session.Effort); changed {
					t.session.Effort = nextEff
					t.session.EffortSeq = max(t.session.EffortSeq, t.session.LastSeq)
				}
			} else if nextEff, changed := protocol.ReconcileEffort(models, effModel, curEff); changed && nextEff == "" {
				t.session.EffortSeq = max(t.session.EffortSeq, t.session.LastSeq)
			}
		case string(protocol.ConfigEffort):
			effModel, _ := resolveEffectiveConfig(ctx, tx, t)
			stored := value
			if stored != "" {
				stored, _ = reconcileOverrideEffort(models, effModel, t.bot.Effort, stored)
			}
			t.session.Effort = stored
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
	if !dropLive && len(daemonOpts) > 0 {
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

func runtimeModels(m model.Machine, runtime protocol.Kind) []protocol.ModelInfo {
	if runtime == "" {
		return nil
	}
	for _, pr := range m.Runtimes {
		if pr.Kind == runtime {
			return pr.Models
		}
	}
	return nil
}

func probedModels(ctx context.Context, tx *model.Queries, machineID string, runtime protocol.Kind) []protocol.ModelInfo {
	if machineID == "" || runtime == "" {
		return nil
	}
	m, err := tx.GetMachine(ctx, machineID)
	if err != nil {
		return nil
	}
	return runtimeModels(m, runtime)
}

func runtimeReportedConfig(ctx context.Context, tx *model.Queries, t acpConfigTarget) (rtModel, rtEffort string) {
	if !t.hasSess {
		return "", ""
	}
	row, err := tx.LastSessionEventWithSeq(ctx, t.session.ID, "config_option_update")
	if err != nil {
		return "", ""
	}
	u, ok := row.Payload.Event.Update.(acp.SessionUpdateConfigOptionUpdate)
	if !ok {
		return "", ""
	}
	if row.Seq > t.session.ModelSeq {
		rtModel, _ = protocol.ModelOf(u)
	}
	if row.Seq > t.session.EffortSeq {
		rtEffort, _ = protocol.EffortOf(u)
	}
	return rtModel, rtEffort
}

func resolveEffectiveConfig(ctx context.Context, tx *model.Queries, t acpConfigTarget) (effModel, effEffort string) {
	defModel, defEffort := t.bot.Model, t.bot.Effort
	if t.kind == "draft" {
		return cmp.Or(t.draft.Model, defModel), cmp.Or(t.draft.Effort, defEffort)
	}
	rtModel, rtEffort := runtimeReportedConfig(ctx, tx, t)
	switch {
	case t.session.Model != "":
		effModel = t.session.Model
	case t.hasSess && t.session.Live:
		effModel = cmp.Or(rtModel, defModel)
	default:
		effModel = cmp.Or(defModel, rtModel)
	}
	switch {
	case t.session.Effort != "":
		effEffort = t.session.Effort
	case t.hasSess && t.session.Live:
		effEffort = cmp.Or(rtEffort, defEffort)
	default:
		effEffort = cmp.Or(defEffort, rtEffort)
	}
	return effModel, effEffort
}

func reconcileOverrideEffort(models []protocol.ModelInfo, effModel, botEffort, override string) (string, bool) {
	nextEff, changed := protocol.ReconcileEffort(models, effModel, override)
	if !changed {
		return override, false
	}
	effDef, _ := protocol.ReconcileEffort(models, effModel, botEffort)
	if nextEff == "" || nextEff == effDef {
		return "", true
	}
	return nextEff, true
}

func computeSessionConfig(ctx context.Context, tx *model.Queries, t acpConfigTarget, models []protocol.ModelInfo) []acp.SessionConfigOption {
	effModel, effEffort := resolveEffectiveConfig(ctx, tx, t)
	effEffort, _ = protocol.ReconcileEffort(models, effModel, effEffort)
	effDefEffort, _ := protocol.ReconcileEffort(models, effModel, t.bot.Effort)
	modelOv, effortOv := t.session.Model != "", t.session.Effort != ""
	if t.kind == "draft" {
		modelOv, effortOv = t.draft.Model != "", t.draft.Effort != ""
	}
	return protocol.SessionConfigState{
		Runtime:        t.runtime,
		Models:         models,
		Model:          effModel,
		Effort:         effEffort,
		DefaultModel:   t.bot.Model,
		DefaultEffort:  effDefEffort,
		ModelOverride:  modelOv,
		EffortOverride: effortOv && effEffort != "",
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
	eVal, _ = protocol.ReconcileEffort(models, mVal, eVal)
	defEffort, _ := protocol.ReconcileEffort(models, mVal, eMeta.Default)
	return protocol.SessionConfigState{
		Runtime:        runtime,
		Models:         models,
		Model:          mVal,
		Effort:         eVal,
		DefaultModel:   mMeta.Default,
		DefaultEffort:  defEffort,
		ModelOverride:  mMeta.Override,
		EffortOverride: eMeta.Override && eVal != "",
	}.Options()
}
