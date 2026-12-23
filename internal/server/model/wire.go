package model

import (
	"cmp"
	"encoding/json"

	"github.com/austiecodes/solax/pkg/protocol"
)

type (
	TaskState     = protocol.TaskState
	WorkflowState = protocol.WorkflowState
	StepState     = protocol.StepState
	MachineState  = protocol.MachineState
)

const (
	TaskQueued    = protocol.TaskQueued
	TaskRunning   = protocol.TaskRunning
	TaskDone      = protocol.TaskDone
	TaskFailed    = protocol.TaskFailed
	TaskCancelled = protocol.TaskCancelled

	WorkflowPending   = protocol.WorkflowPending
	WorkflowRunning   = protocol.WorkflowRunning
	WorkflowWaiting   = protocol.WorkflowWaiting
	WorkflowDone      = protocol.WorkflowDone
	WorkflowFailed    = protocol.WorkflowFailed
	WorkflowCancelled = protocol.WorkflowCancelled

	StepPending = protocol.StepPending
	StepDone    = protocol.StepDone
	StepFailed  = protocol.StepFailed

	MachinePending  = protocol.MachinePending
	MachineApproved = protocol.MachineApproved
	MachineRevoked  = protocol.MachineRevoked
)

func WireTask(j Task, botName, machineName, projectName string) protocol.Task {
	parent := j.ParentSessionID
	if j.WorkflowID != "" {
		parent = protocol.PublicSessionID("workflow", j.WorkflowID)
	}
	return protocol.Task{
		ID: j.ID, Number: j.Number, TargetKind: j.TargetKind,
		Bot: botName, BotID: string(j.BotID), MachineID: j.MachineID, Machine: machineName, Runtime: j.Runtime,
		Project: projectName, ProjectID: j.ProjectID, SessionID: j.SessionID,
		RequestedBy: string(j.RequestedBy), TurnBy: string(j.TurnBy), WorkflowID: j.WorkflowID, ChatID: j.ChatID, ParentSessionID: parent,
		Title: j.Title, Prompt: j.Prompt, State: j.State,
		Result: j.Result, Error: j.Error, CreatedAt: j.CreatedAt, UpdatedAt: j.UpdatedAt,
	}
}

func WireChat(c Chat) protocol.Chat {
	return protocol.Chat{
		ID: c.ID, SessionID: c.SessionID, Title: c.Title,
		CreatedAt: c.CreatedAt, UpdatedAt: c.UpdatedAt,
	}
}

func WirePendingInput(in Input) protocol.PendingInput {
	state := protocol.InputQueued
	if in.Sent && in.Mode == protocol.ModeSteer {
		state = protocol.InputSteering
	}
	return protocol.PendingInput{
		ID: in.ID, SessionID: in.SessionID, Mode: in.Mode, State: state,
		Author: string(in.Author), MessageID: cmp.Or(in.MessageID, in.ID), Text: in.Text, CreatedAt: in.CreatedAt,
	}
}

func WireWorkflow(w Workflow, steps []WorkflowStep, full bool) protocol.Workflow {
	out := protocol.Workflow{
		ID: w.ID, ChatID: w.ChatID, ParentSessionID: w.ParentSessionID, Name: w.Name, Title: w.Title,
		RequestedBy: string(w.RequestedBy), ResumeFrom: w.ResumeFrom,
		State: w.State, Error: w.Error, Logs: w.Logs, CreatedAt: w.CreatedAt, UpdatedAt: w.UpdatedAt,
	}
	if w.Result != "" {
		out.Result = json.RawMessage(w.Result)
	}
	if full {
		out.Source = w.Source
		if w.ArgsJSON != "" && w.ArgsJSON != "null" {
			out.Args = json.RawMessage(w.ArgsJSON)
		}
		_ = json.Unmarshal([]byte(w.MetaJSON), &out.Meta)
		for _, s := range steps {
			ws := protocol.WorkflowStep{
				Key: s.Key, Seq: s.Seq, Kind: s.Kind, Target: s.TargetID, Phase: s.Phase, Label: s.Label,
				Question: s.Question.WorkflowQuestion,
				Loop:     s.Loop, Round: s.Round, MaxRounds: s.MaxRounds, State: s.State,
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
