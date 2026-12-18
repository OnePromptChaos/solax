package remote

import (
	"context"
	"errors"
	"slices"
	"strings"

	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/protocol"
)

type form struct {
	ctx      context.Context
	question protocol.WorkflowQuestion
	reply    chan acp.CreateElicitationResponse
}

func (s *State) question(ctx context.Context, req acp.CreateElicitationRequestFormSession, post func(func())) (acp.CreateElicitationResponse, error) {
	key, ok, err := req.Meta.Get[protocol.ACPQuestion](protocol.ACPQuestionKey)
	if err != nil || !ok || key.WorkflowID == "" || key.StepKey == "" || req.SessionID == "" {
		return nil, errors.New("missing workflow or step in form")
	}
	schema := req.RequestedSchema
	if schema.Type != acp.ElicitationSchemaTypeObject || req.Message == "" {
		return nil, errors.New("invalid workflow form")
	}
	q := protocol.WorkflowQuestion{Prompt: req.Message}
	if choice, exists := schema.Properties["choice"]; exists {
		prop, ok := choice.(acp.ElicitationPropertySchemaString)
		if !ok || len(prop.Enum) == 0 || !slices.Equal(schema.Required, []string{"choice"}) {
			return nil, errors.New("expected a list of choices")
		}
		q.Options = prop.Enum
	} else if _, ok := schema.Properties["text"].(acp.ElicitationPropertySchemaString); !ok || !slices.Equal(schema.Required, []string{"text"}) {
		return nil, errors.New("expected a text answer")
	}
	f := &form{ctx: ctx, question: q, reply: make(chan acp.CreateElicitationResponse, 1)}
	post(func() {
		if ctx.Err() != nil {
			return
		}
		if string(req.SessionID) != s.publicID("workflow", key.WorkflowID) {
			close(f.reply)
			return
		}
		s.link.forms[key] = f
		s.data.markItem(key.WorkflowID)
		s.notify()
	})
	select {
	case response, ok := <-f.reply:
		if !ok {
			return nil, errors.New("the form does not match its workflow session")
		}
		return response, nil
	case <-ctx.Done():
		post(func() {
			if s.link.forms[key] == f {
				delete(s.link.forms, key)
				s.notify()
			}
		})
		return nil, ctx.Err()
	}
}

func (s *State) Question(id string, step protocol.WorkflowStep) (protocol.WorkflowQuestion, bool) {
	if s.client == nil && step.Question != nil {
		return *step.Question, true
	}
	if s.link != nil {
		key := protocol.ACPQuestion{WorkflowID: id, StepKey: step.Key}
		if f := s.link.forms[key]; f != nil && f.ctx.Err() == nil {
			return f.question, true
		}
	}
	return protocol.WorkflowQuestion{}, false
}

func (s *State) AnswerWorkflow(id string, answer protocol.AnswerRequest, done func(error)) {
	fail := func(err error) {
		s.fail(err)
		done(err)
	}
	l := s.link
	if l == nil {
		fail(ErrNoClient)
		return
	}
	key := protocol.ACPQuestion{WorkflowID: id, StepKey: answer.StepKey}
	f := l.forms[key]
	if f == nil || f.ctx.Err() != nil || l.answers[key] != nil {
		fail(errors.New("this question is no longer pending"))
		return
	}
	text := strings.TrimSpace(answer.Text)
	if opts := f.question.Options; len(opts) > 0 && !slices.Contains(opts, answer.Choice) || len(opts) == 0 && (answer.Choice != "" || text == "") {
		fail(errors.New("invalid workflow answer"))
		return
	}
	response := acp.CreateElicitationResponseAccept{Content: map[string]acp.ElicitationContentValue{}}
	for name, value := range map[string]string{"choice": answer.Choice, "text": text} {
		if value != "" {
			field, err := acp.NewElicitationContentValue(value)
			if err != nil {
				fail(err)
				return
			}
			response.Content[name] = field
		}
	}
	ack := make(chan error, 1)
	l.answers[key] = ack
	delete(l.forms, key)
	f.reply <- response
	s.do(l, func(ctx context.Context) (func(), error) {
		select {
		case err := <-ack:
			return nil, err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}, func(err error) {
		delete(l.answers, key)
		done(err)
	})
}

func (s *State) DeclineWorkflow(id, stepKey string) {
	l := s.link
	if l == nil {
		return
	}
	key := protocol.ACPQuestion{WorkflowID: id, StepKey: stepKey}
	f := l.forms[key]
	if f == nil || f.ctx.Err() != nil || l.answers[key] != nil {
		return
	}
	delete(l.forms, key)
	f.reply <- acp.CreateElicitationResponseDecline{}
	s.notify()
}

func (s *State) answered(result protocol.ACPAnswerResult) {
	key := protocol.ACPQuestion{WorkflowID: result.WorkflowID, StepKey: result.StepKey}
	if ack := s.link.answers[key]; ack != nil {
		var err error
		if result.Error != "" {
			err = errors.New(result.Error)
		}
		select {
		case ack <- err:
		default:
		}
	}
}
