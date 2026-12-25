package service

import (
	"context"
	"fmt"
	"strings"

	"github.com/austiecodes/solax/internal/errs"
	"github.com/austiecodes/solax/internal/server/model"
	"github.com/austiecodes/solax/pkg/protocol"
)

type TaskTarget struct {
	Bot, Machine string
	Runtime      protocol.Kind
}

type resolvedTarget struct {
	Kind    protocol.TargetKind
	Bot     model.Bot
	HasBot  bool
	Machine model.Machine
	Runtime protocol.Kind
}

func (t resolvedTarget) botID() model.OptionalID { return model.OptionalID(t.Bot.ID) }

func (t resolvedTarget) label() string {
	if t.HasBot {
		return t.Bot.Name
	}
	return string(t.Runtime)
}

func (t resolvedTarget) defaultModel() string    { return t.Bot.Model }
func (t resolvedTarget) defaultEffort() string   { return botDefaultEffort(t.Bot) }
func (t resolvedTarget) instructions() string    { return t.Bot.Instructions }
func (t resolvedTarget) options() map[string]any { return t.Bot.Options }

func (t resolvedTarget) maxConcurrent() int {
	if t.HasBot {
		return t.Bot.MaxConcurrent
	}
	return DefaultMaxConcurrent
}

func (t resolvedTarget) slotKey() string {
	return protocol.SessionStart{BotID: t.Bot.ID, Runtime: t.Runtime}.Slot()
}

func (t resolvedTarget) deliverySlotKey() string {
	return t.Machine.ID + ":" + t.slotKey()
}

func (t resolvedTarget) subject() string {
	return model.SessionSubject(t.Kind, t.Bot.ID, t.Machine.ID, t.Runtime)
}

func resolveTaskTarget(ctx context.Context, tx *model.Queries, a model.Actor, target TaskTarget, projectRef string) (t resolvedTarget, p model.Project, err error) {
	target.Bot = strings.TrimSpace(target.Bot)
	target.Machine = strings.TrimSpace(target.Machine)
	if target.Bot != "" {
		if target.Machine != "" || target.Runtime != "" {
			return t, p, fmt.Errorf("%w: a bot cannot be combined with a machine or runtime", errs.ErrInvalid)
		}
		t.Bot, err = resolveBotRef(ctx, tx, a, target.Bot)
		if err != nil {
			return t, p, err
		}
		t.Kind, t.HasBot, t.Runtime = protocol.TargetBot, true, t.Bot.Runtime
	} else {
		if target.Runtime == "" {
			return t, p, fmt.Errorf("%w: specify a bot or a runtime", errs.ErrInvalid)
		}
		if !runtimeName.MatchString(string(target.Runtime)) {
			return t, p, fmt.Errorf("%w: invalid runtime name %q", errs.ErrInvalid, target.Runtime)
		}
		t.Kind, t.Runtime = protocol.TargetDirect, target.Runtime
	}

	switch {
	case t.HasBot:
		t.Machine, err = tx.GetMachine(ctx, t.Bot.MachineID)
	case target.Machine != "":
		t.Machine, err = resolveMachine(ctx, tx, a, target.Machine)
	}
	if err != nil {
		return t, p, err
	}
	if t.Machine.ID != "" {
		if err = owned(a, t.Machine.OwnerID); err != nil {
			return t, p, err
		}
	}

	if strings.TrimSpace(projectRef) != "" {
		p, err = resolveProjectRefOnMachine(ctx, tx, a, projectRef, t.Machine.ID)
		if err != nil {
			return t, p, err
		}
		if _, err = projectWorkspace(p); err != nil {
			return t, p, err
		}
	}
	if t.Machine.ID == "" {
		if p.ID != "" {
			t.Machine, err = tx.GetMachine(ctx, p.MachineID)
		} else {
			t.Machine, err = resolveMachine(ctx, tx, a, target.Machine)
		}
		if err != nil {
			return t, p, err
		}
		if err = owned(a, t.Machine.OwnerID); err != nil {
			return t, p, err
		}
	}
	if p.ID != "" && p.MachineID != t.Machine.ID {
		return t, p, fmt.Errorf("%w: project %q is on another machine", errs.ErrInvalid, p.Name)
	}
	if !t.HasBot {
		err = validateRuntime(t.Machine, t.Runtime)
	}
	return t, p, err
}

func loadTaskTarget(ctx context.Context, tx *model.Queries, kind protocol.TargetKind, botID model.OptionalID, machineID string, runtime protocol.Kind) (resolvedTarget, error) {
	t := resolvedTarget{Kind: kind, Runtime: runtime, HasBot: kind == protocol.TargetBot}
	var err error
	t.Machine, err = tx.GetMachine(ctx, machineID)
	if err != nil {
		return t, err
	}
	if t.HasBot {
		t.Bot, err = tx.GetBot(ctx, string(botID))
		if err == nil && (t.Bot.MachineID != machineID || t.Bot.Runtime != runtime) {
			return t, errs.ErrForbidden
		}
	}
	return t, err
}
