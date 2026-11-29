package model

import (
	"encoding/json"

	"github.com/austiecodes/solax/pkg/protocol"
)

func WireTask(j Task, agentName, projectName string) protocol.Task {
	return protocol.Task{
		ID: string(j.ID), Agent: agentName, AgentID: string(j.AgentID), Project: projectName, ProjectID: string(j.ProjectID), SessionID: string(j.SessionID),
		RequestedBy: string(j.RequestedBy), TurnBy: string(j.TurnBy), WorkflowID: string(j.WorkflowID), Title: j.Title, Prompt: j.Prompt, State: string(j.State),
		Result: j.Result, Error: j.Error, CreatedAt: j.CreatedAt, UpdatedAt: j.UpdatedAt,
	}
}

func WireMessage(m Message) protocol.Message {
	return protocol.Message{
		ID: string(m.ID), Seq: m.Seq, Author: protocol.Author{Kind: string(m.Author.Kind), ID: string(m.Author.ID)},
		Kind: string(m.Kind), Text: m.Text, CreatedAt: m.CreatedAt,
	}
}

func WireWorkflow(w Workflow, steps []WorkflowStep, full bool) protocol.Workflow {
	out := protocol.Workflow{
		ID: string(w.ID), Name: w.Name, Title: w.Title, RequestedBy: string(w.RequestedBy), ResumeFrom: string(w.ResumeFrom),
		State: string(w.State), Error: w.Error, Logs: w.Logs, CreatedAt: w.CreatedAt, UpdatedAt: w.UpdatedAt,
	}
	if w.Result != "" {
		out.Result = json.RawMessage(w.Result)
	}
	if full {
		out.Source = w.Source
		for _, s := range steps {
			ws := protocol.WorkflowStep{
				Key: s.Key, Seq: s.Seq, Kind: s.Kind, Target: s.TargetID, Phase: s.Phase, Label: s.Label,
				Loop: s.Loop, Round: s.Round, MaxRounds: s.MaxRounds, State: string(s.State),
				CreatedAt: s.CreatedAt, UpdatedAt: s.UpdatedAt,
			}
			if s.OutputJSON != "" {
				ws.Output = json.RawMessage(s.OutputJSON)
			}
			out.Steps = append(out.Steps, ws)
		}
	}
	return out
}

func WireSaved(s SavedWorkflow, full bool) protocol.SavedWorkflow {
	out := protocol.SavedWorkflow{Name: s.Name, Description: s.Description, UpdatedAt: s.UpdatedAt}
	_ = json.Unmarshal([]byte(s.MetaJSON), &out.Meta)
	if full {
		out.Source = s.Source
	}
	return out
}
