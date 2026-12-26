package service

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/austiecodes/solax/internal/errs"
	"github.com/austiecodes/solax/internal/server/model"
	"github.com/austiecodes/solax/pkg/protocol"
)

const DefaultMaxConcurrent = 4

type BotSpec struct {
	Machine       string
	Name          string
	Description   string
	Instructions  string
	Runtime       protocol.Kind
	Model         string
	Effort        string
	Options       map[string]any
	MaxConcurrent int
}

type BotPatch struct {
	Description   *string
	Instructions  *string
	Model         *string
	Effort        *string
	Options       map[string]any
	MaxConcurrent *int
}

var runtimeName = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)

func (s *Service) CreateBot(ctx context.Context, a model.Actor, spec BotSpec) (model.Bot, error) {
	if err := requireHuman(a); err != nil {
		return model.Bot{}, err
	}
	spec.Name = strings.TrimSpace(spec.Name)
	if spec.Name == "" {
		return model.Bot{}, fmt.Errorf("%w: bot name is required", errs.ErrInvalid)
	}
	if !utf8.ValidString(spec.Name) || strings.IndexFunc(spec.Name, unicode.IsControl) >= 0 {
		return model.Bot{}, fmt.Errorf("%w: bot name must be valid UTF-8 without control characters", errs.ErrInvalid)
	}
	if !runtimeName.MatchString(string(spec.Runtime)) {
		return model.Bot{}, fmt.Errorf("%w: runtime must be one of %s, or one that the machine reports", errs.ErrInvalid, kindList())
	}
	switch {
	case spec.MaxConcurrent == 0:
		spec.MaxConcurrent = DefaultMaxConcurrent
	case spec.MaxConcurrent < 0:
		return model.Bot{}, fmt.Errorf("%w: max_concurrent must be at least 1", errs.ErrInvalid)
	}
	var bot model.Bot
	err := s.store.Atomic(ctx, func(tx *model.Queries) error {
		m, err := resolveMachine(ctx, tx, a, spec.Machine)
		if err != nil {
			return err
		}
		if err := validateRuntime(m, spec.Runtime); err != nil {
			return err
		}
		if _, err := tx.GetBotByName(ctx, m.ID, spec.Name); err == nil {
			return fmt.Errorf("%w: bot %q already exists on machine %q", errs.ErrConflict, spec.Name, m.Name)
		} else if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		now := s.clock()
		bot = model.Bot{
			ID: model.NewIDAt(model.PrefixBot, now), MachineID: m.ID, Name: spec.Name, Description: strings.TrimSpace(spec.Description),
			Instructions: strings.TrimSpace(spec.Instructions), Runtime: spec.Runtime, Model: strings.TrimSpace(spec.Model),
			Effort: strings.TrimSpace(spec.Effort), Options: spec.Options,
			MaxConcurrent: spec.MaxConcurrent, CreatedAt: now,
		}
		return tx.SaveBot(ctx, model.SaveBotParams(bot))
	})
	if err == nil {
		s.publish(ctx, a.OwnerID, Event{Name: PushBots})
	}
	return bot, err
}

func (s *Service) UpdateBot(ctx context.Context, a model.Actor, ref string, p BotPatch) (model.Bot, error) {
	if err := requireHuman(a); err != nil {
		return model.Bot{}, err
	}
	if p.MaxConcurrent != nil && *p.MaxConcurrent < 1 {
		return model.Bot{}, fmt.Errorf("%w: max_concurrent must be at least 1", errs.ErrInvalid)
	}
	var bot model.Bot
	err := s.store.Atomic(ctx, func(tx *model.Queries) error {
		var err error
		if bot, err = resolveBotRef(ctx, tx, a, ref); err != nil {
			return err
		}
		if p.Description != nil {
			bot.Description = strings.TrimSpace(*p.Description)
		}
		if p.Instructions != nil {
			bot.Instructions = strings.TrimSpace(*p.Instructions)
		}
		if p.Model != nil {
			bot.Model = strings.TrimSpace(*p.Model)
		}
		if p.Effort != nil {
			bot.Effort = strings.TrimSpace(*p.Effort)
		}
		if p.Options != nil {
			bot.Options = p.Options
		}
		if p.MaxConcurrent != nil {
			bot.MaxConcurrent = *p.MaxConcurrent
		}
		return tx.SaveBot(ctx, model.SaveBotParams(bot))
	})
	if err == nil {
		s.publish(ctx, a.OwnerID, Event{Name: PushBots})
	}
	return bot, err
}

func (s *Service) DeleteBot(ctx context.Context, a model.Actor, ref string) error {
	if err := requireHuman(a); err != nil {
		return err
	}
	err := s.store.Atomic(ctx, func(tx *model.Queries) error {
		bot, err := resolveBotRef(ctx, tx, a, ref)
		if err != nil {
			return err
		}
		bot.Deleted = true
		return tx.SaveBot(ctx, model.SaveBotParams(bot))
	})
	if err == nil {
		s.publish(ctx, a.OwnerID, Event{Name: PushBots})
	}
	return err
}

func kindList() string {
	names := make([]string, len(protocol.BuiltinKinds))
	for i, k := range protocol.BuiltinKinds {
		names[i] = string(k)
	}
	return strings.Join(names[:len(names)-1], ", ") + " or " + names[len(names)-1]
}

func resolveMachine(ctx context.Context, db *model.Queries, a model.Actor, ref string) (model.Machine, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return model.Machine{}, fmt.Errorf("%w: machine is required", errs.ErrInvalid)
	}
	found, err := db.FindMachines(ctx, a.OwnerID, ref)
	if err != nil {
		return model.Machine{}, err
	}
	switch len(found) {
	case 0:
		return model.Machine{}, fmt.Errorf("machine %q: %w", ref, errs.ErrNotFound)
	case 1:
		return found[0], nil
	}
	return model.Machine{}, fmt.Errorf("%w: machine name %q is not unique. Use its ID", errs.ErrInvalid, ref)
}

func resolveBotRef(ctx context.Context, db *model.Queries, a model.Actor, ref string) (model.Bot, error) {
	ref = strings.TrimSpace(ref)
	matches, err := db.FindBots(ctx, a.OwnerID, ref)
	if err == nil && len(matches) == 0 && strings.HasPrefix(ref, "@") {
		ref = strings.TrimPrefix(ref, "@")
		matches, err = db.FindBots(ctx, a.OwnerID, ref)
	}
	if err != nil {
		return model.Bot{}, err
	}
	switch len(matches) {
	case 0:
		return model.Bot{}, fmt.Errorf("bot %q: %w", ref, errs.ErrNotFound)
	case 1:
		return matches[0].Bot, nil
	}
	choices := make([]string, 0, len(matches))
	for _, match := range matches {
		choices = append(choices, fmt.Sprintf("%q (%s)", match.MachineName, match.Bot.ID))
	}
	return model.Bot{}, fmt.Errorf("%w: bot %q exists on multiple machines. Use a bot ID from %s",
		errs.ErrInvalid, ref, strings.Join(choices, ", "))
}

type BotView struct {
	model.Bot
	MachineName string
	Online      bool
}

func botView(bot model.Bot, machineName string, online bool, runtimes model.Runtimes) BotView {
	m := model.Machine{Online: online, Runtimes: runtimes}
	return BotView{Bot: bot, MachineName: machineName, Online: m.Online && m.HasRuntime(bot.Runtime)}
}

func (s *Service) Bots(ctx context.Context, a model.Actor) ([]BotView, error) {
	if err := requireActor(a); err != nil {
		return nil, err
	}
	rows, err := s.store.Read.ListBotsByOwner(ctx, a.OwnerID)
	if err != nil {
		return nil, err
	}
	out := make([]BotView, len(rows))
	for i, row := range rows {
		out[i] = botView(row.Bot, row.MachineName, row.MachineOnline, row.MachineRuntimes)
	}
	return out, nil
}

func (s *Service) BotView(ctx context.Context, a model.Actor, id string) (BotView, error) {
	if err := requireActor(a); err != nil {
		return BotView{}, err
	}
	row, err := s.store.Read.GetBotView(ctx, a.OwnerID, id)
	if err != nil {
		return BotView{}, err
	}
	return botView(row.Bot, row.MachineName, row.MachineOnline, row.MachineRuntimes), nil
}

func validateRuntime(m model.Machine, runtime protocol.Kind) error {
	if !slices.Contains(protocol.BuiltinKinds, runtime) && !m.Reports(runtime) {
		return fmt.Errorf("%w: machine %s does not report runtime %q. The built-in runtimes are %s", errs.ErrInvalid, m.Name, runtime, kindList())
	}
	return nil
}
