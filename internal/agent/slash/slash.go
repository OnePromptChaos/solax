package slash

import (
	"context"
	"fmt"
	"strings"

	"github.com/austiecodes/solax/internal/agent"
	"github.com/austiecodes/solax/internal/agent/proc"
	"github.com/austiecodes/solax/internal/errs"
	"github.com/austiecodes/solax/pkg/command"
	"github.com/austiecodes/solax/pkg/protocol"
)

type Call struct {
	ID      string
	Input   protocol.Input
	Command command.Command
	Matched bool
	Name    string
	Args    string
}

func (c Call) CanonicalText() string {
	if c.Matched {
		return command.Format(c.Command.Name, c.Args)
	}
	return command.Format(c.Name, c.Args)
}

type Handler func(ctx context.Context, call Call) (agent.Accepted, error)

type Router struct {
	Kind     protocol.Kind
	Commands func() []command.Command
	Handlers map[string]Handler
	Fallback Handler
}

func (r Router) Parse(id string, in protocol.Input) (Call, error) {
	name, args, ok := command.Parse(in.Text())
	if !ok {
		return Call{}, fmt.Errorf("%s: invalid command %q: %w", r.Kind, in.Text(), errs.ErrInvalid)
	}
	var cmds []command.Command
	if r.Commands != nil {
		cmds = r.Commands()
	}
	if cmd, ok := command.Match(cmds, name); ok {
		return Call{
			ID:      id,
			Input:   in,
			Command: cmd,
			Matched: true,
			Name:    strings.ToLower(cmd.Name),
			Args:    args,
		}, nil
	}
	return Call{
		ID:    id,
		Input: in,
		Name:  strings.ToLower(name),
		Args:  args,
	}, nil
}

func (r Router) Dispatch(ctx context.Context, id string, in protocol.Input, em *proc.Emitter, markSeen func(string)) (agent.Accepted, error) {
	call, err := r.Parse(id, in)
	if err != nil {
		return agent.Accepted{}, err
	}
	if call.Matched && !call.Command.Supported() {
		if markSeen != nil {
			markSeen(in.Ref())
		}
		if em != nil {
			em.Emit(agent.UserMessage(call.ID, in.Text()), UnsupportedNotice(call.Command), agent.CommandCompleted())
		}
		return agent.Accepted{Handled: true}, nil
	}
	var h Handler
	if r.Handlers != nil {
		h = r.Handlers[call.Name]
	}
	if h == nil {
		h = r.Fallback
	}
	if h == nil {
		return agent.Accepted{}, fmt.Errorf("%s: unsupported command /%s: %w", r.Kind, call.Name, errs.ErrInvalid)
	}
	acc, err := h(ctx, call)
	if err == nil && markSeen != nil {
		markSeen(in.Ref())
	}
	return acc, err
}

func Terminal(name, desc string) command.Command {
	return command.Command{
		Name:        name,
		Description: desc,
		Source:      command.SourceBuiltin,
		Unsupported: command.UnsupportedTerminal,
	}
}

func UnsupportedNotice(cmd command.Command) protocol.Event {
	return agent.Notice("", "error", "command_unsupported", fmt.Sprintf("/%s is not supported: %s", cmd.Name, cmd.Unsupported))
}

func SettleError(em *proc.Emitter, code, msg string) agent.Accepted {
	em.Emit(agent.Notice("", "error", code, msg), agent.CommandCompleted())
	return agent.Accepted{Handled: true}
}

func SettleWarn(em *proc.Emitter, code, msg string) agent.Accepted {
	em.Emit(agent.Notice("", "warn", code, msg), agent.CommandCompleted())
	return agent.Accepted{Handled: true}
}
