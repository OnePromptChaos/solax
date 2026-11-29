package service

import (
	"context"
	"fmt"
	"strings"

	"github.com/austiecodes/solax/internal/server/model"
)

// Status reminders of the Super Agent. The server keeps the facts that the
// Super Agent session last saw: the state of each machine and worker
// agent. Before each delivery, it compares them with the current state and
// puts only the changes in a [status] block before the input. A change
// never wakes the Super Agent: it goes with the next waking input. An
// agent that goes offline and comes back before that input is no change.

// statusMax bounds the lines of one [status] block.
const statusMax = 20

// superStatus returns the [status] block of a delivery to the Super Agent
// session, and the facts to save when the daemon accepts the delivery (nil
// when the saved facts stay).
//
// The first delivery saves the facts and reports nothing: the Super Agent
// reads the agents with "solax agent list" when it needs them. Saved facts
// are never empty, because the machine of the Super Agent is one of them.
func superStatus(ctx context.Context, db model.Querier, sessionID, owner model.ID) (block string, save []model.Fact, err error) {
	now, err := facts(ctx, db, owner)
	if err != nil {
		return "", nil, err
	}
	seen, err := model.ListFacts(ctx, db, sessionID)
	if err != nil {
		return "", nil, err
	}
	if len(seen) == 0 {
		return "", now, nil
	}
	block = statusChanges(seen, now)
	if block == "" {
		return "", nil, nil
	}
	return block, now, nil
}

// facts returns the current state of the approved machines of an owner,
// each followed by its worker agents.
func facts(ctx context.Context, db model.Querier, owner model.ID) ([]model.Fact, error) {
	machines, err := model.ListMachines(ctx, db, owner)
	if err != nil {
		return nil, err
	}
	agents, err := model.ListAgents(ctx, db)
	if err != nil {
		return nil, err
	}
	byMachine := map[model.ID][]model.Agent{}
	for _, ag := range agents {
		if ag.Role != model.RoleSuper {
			byMachine[ag.MachineID] = append(byMachine[ag.MachineID], ag)
		}
	}
	var out []model.Fact
	for _, m := range machines {
		if m.State != model.MachineApproved {
			continue
		}
		out = append(out, model.Fact{Object: m.ID, Label: "machine " + m.Name, State: onlineWord(m.Online)})
		for _, ag := range byMachine[m.ID] {
			out = append(out, model.Fact{
				Object: ag.ID, Label: fmt.Sprintf("agent %s@%s (%s)", ag.Name, m.Name, ag.Runtime), State: agentState(m, ag),
			})
		}
	}
	return out, nil
}

func agentState(m model.Machine, ag model.Agent) string {
	switch {
	case !m.Online:
		return "offline"
	case !m.HasRuntime(ag.Runtime):
		return fmt.Sprintf("offline: no working %s CLI", ag.Runtime)
	}
	return "online"
}

// statusChanges returns the [status] block of the change from the facts
// seen to the facts now, or "" when nothing changed.
func statusChanges(seen, now []model.Fact) string {
	gone := make(map[model.ID]model.Fact, len(seen))
	for _, f := range seen {
		gone[f.Object] = f
	}
	var lines []string
	for _, f := range now {
		was, ok := gone[f.Object]
		delete(gone, f.Object)
		switch {
		case !ok:
			lines = append(lines, "- "+f.Label+": new, "+f.State)
		case was != f:
			lines = append(lines, "- "+f.Label+": "+f.State)
		}
	}
	for _, f := range seen {
		if _, ok := gone[f.Object]; ok {
			lines = append(lines, "- "+f.Label+": removed")
		}
	}
	if len(lines) == 0 {
		return ""
	}
	if n := len(lines) - statusMax; n > 0 {
		lines = append(lines[:statusMax], fmt.Sprintf("- [+%d more; run: solax agent list]", n))
	}
	return "[status] changes since your last input:\n" + strings.Join(lines, "\n")
}
