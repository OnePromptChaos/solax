package service

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/austiecodes/solax/internal/errs"
	"github.com/austiecodes/solax/internal/server/model"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/protocol"
)

func SendToSuper(ctx context.Context, a model.Actor, text string) (model.Message, error) {
	return SendToSuperChat(ctx, a, "", text, "")
}

func SuperChats(ctx context.Context, a model.Actor) ([]protocol.Chat, error) {
	if err := requireManager(a); err != nil {
		return nil, err
	}
	rows, err := model.Read.ListChatStates(ctx, a.OwnerID, 200)
	if err != nil {
		return nil, model.DBError(err)
	}
	if len(rows) == 0 {
		c, err := DefaultSuperChat(ctx, a)
		if errors.Is(err, errs.ErrNotFound) {
			return []protocol.Chat{}, nil
		}
		if err != nil {
			return nil, err
		}
		return []protocol.Chat{c}, nil
	}
	out := make([]protocol.Chat, len(rows))
	for i, row := range rows {
		out[i] = model.WireChat(row.Chat)
		out[i].Busy, out[i].Queued = row.Busy != 0, row.Queued
	}
	return out, nil
}

func DefaultSuperChat(ctx context.Context, a model.Actor) (protocol.Chat, error) {
	if err := requireManager(a); err != nil {
		return protocol.Chat{}, err
	}
	var out protocol.Chat
	err := model.Atomic(ctx, func(tx *model.Queries) error {
		ag, err := tx.SuperAgent(ctx)
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("no Super Agent is set up: %w", errs.ErrNotFound)
		}
		if err != nil {
			return err
		}
		c, err := ensureDefaultChat(ctx, tx, a.OwnerID, ag.ID)
		if err != nil {
			return err
		}
		out, err = wireChatState(ctx, tx, c)
		return err
	})
	return out, err
}

func CreateChat(ctx context.Context, a model.Actor, title string) (model.Chat, error) {
	if err := requireHuman(a); err != nil {
		return model.Chat{}, err
	}
	var c model.Chat
	err := model.Atomic(ctx, func(tx *model.Queries) error {
		ag, err := tx.SuperAgent(ctx)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		c, err = createChat(ctx, tx, a.OwnerID, ag.ID, chatTitle(title))
		return err
	})
	if err != nil {
		return model.Chat{}, err
	}
	Publish(ctx, a.OwnerID, PushChat, model.WireChat(c))
	return c, nil
}

func RenameChat(ctx context.Context, a model.Actor, chatID, title string) (protocol.Chat, error) {
	if err := requireHuman(a); err != nil {
		return protocol.Chat{}, err
	}
	title = strings.TrimSpace(firstLine(title))
	if title == "" || len([]rune(title)) > chatTitleMax {
		return protocol.Chat{}, fmt.Errorf("%w: chat title must have 1 to %d characters", errs.ErrInvalid, chatTitleMax)
	}
	var out protocol.Chat
	err := model.Atomic(ctx, func(tx *model.Queries) error {
		c, err := tx.RenameChat(ctx, title, a.OwnerID, chatID)
		if err != nil {
			return err
		}
		out, err = wireChatState(ctx, tx, c)
		return err
	})
	if err == nil {
		Publish(ctx, a.OwnerID, PushChat, out)
	}
	return out, err
}

const chatTitleMax = 60

func chatTitle(text string) string {
	r := []rune(strings.TrimSpace(firstLine(text)))
	if len(r) <= chatTitleMax {
		return string(r)
	}
	return strings.TrimSpace(string(r[:chatTitleMax-1])) + "…"
}

func wireChatState(ctx context.Context, db *model.Queries, c model.Chat) (protocol.Chat, error) {
	out := model.WireChat(c)
	if c.SessionID == "" {
		return out, nil
	}
	ses, err := db.GetSession(ctx, c.SessionID)
	if errors.Is(err, sql.ErrNoRows) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	out.Busy, out.Queued, err = chatActivity(ctx, db, ses)
	return out, err
}

func chatActivity(ctx context.Context, db *model.Queries, ses model.Session) (busy, queued bool, err error) {
	activity, err := db.ChatInputActivity(ctx, ses.ID)
	return ses.Live && (ses.State == protocol.SessionBusy || activity.Sent), activity.Queued, err
}

func queueChatUpdate(ctx context.Context, tx *model.Queries, ses model.Session, post *afterCommit) error {
	if ses.TaskID != "" {
		return nil
	}
	c, err := tx.GetChatBySession(ctx, ses.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return queueChatPush(ctx, tx, c, post)
}

func queueChatPush(ctx context.Context, db *model.Queries, c model.Chat, post *afterCommit) error {
	out, err := wireChatState(ctx, db, c)
	if err != nil {
		return err
	}
	post.add(func() { Publish(context.WithoutCancel(ctx), c.OwnerID, PushChat, out) })
	return nil
}

func SendToSuperChat(ctx context.Context, a model.Actor, chatID, text string, mode protocol.InputMode) (model.Message, error) {
	if err := requireHuman(a); err != nil {
		return model.Message{}, err
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return model.Message{}, fmt.Errorf("%w: empty message", errs.ErrInvalid)
	}
	switch mode {
	case "", protocol.ModeFollowUp, protocol.ModeSteer:
	default:
		return model.Message{}, fmt.Errorf("%w: mode %q: want follow_up or steer", errs.ErrInvalid, mode)
	}
	var (
		m    model.Message
		chat model.Chat
		post afterCommit
	)
	err := model.Atomic(ctx, func(tx *model.Queries) error {
		post = nil
		ag, err := tx.SuperAgent(ctx)
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("no Super Agent is set up: %w", errs.ErrNotFound)
		}
		if err != nil {
			return err
		}
		if chatID == "" {
			chat, err = ensureDefaultChat(ctx, tx, a.OwnerID, ag.ID)
		} else if chat, err = tx.GetChat(ctx, chatID); err == nil {
			err = owned(a, chat.OwnerID)
		}
		if err != nil {
			return err
		}
		ses, err := ensureChatSession(ctx, tx, &chat, ag.ID)
		if err != nil {
			return err
		}
		if err := permitCommand(ctx, tx, ag, ses.ID, text); err != nil {
			return err
		}
		busy, err := chatBusy(ctx, tx, ses)
		if err != nil {
			return err
		}
		inMode := protocol.ModePrompt
		if busy {
			inMode = protocol.ModeFollowUp
			if mode == protocol.ModeSteer {
				inMode = protocol.ModeSteer
			}
		}
		now := clock()
		if chat.Title == "" && !strings.HasPrefix(text, "/") {
			chat.Title = chatTitle(text)
		}
		chat.UpdatedAt = now
		if err := tx.UpdateChat(ctx, chat.Title, chat.UpdatedAt, chat.ID); err != nil {
			return err
		}
		m, err = tx.AppendMessage(ctx, model.Message{
			ID: model.NewIDAt(model.PrefixMessage, now), OwnerID: a.OwnerID, ChatID: chat.ID, AuthorKind: a.Kind, AuthorID: a.ID, Kind: model.MessageChat, Text: text, CreatedAt: now,
		})
		if err != nil {
			return err
		}
		if err := tx.AddInput(ctx, model.AddInputParams{
			ID: model.NewIDAt(model.PrefixInput, now), SessionID: ses.ID, Mode: inMode, Author: a.Kind, Text: text, MessageID: m.ID, CreatedAt: now,
		}); err != nil {
			return err
		}
		return queueSessionInputsFor(ctx, tx, a.OwnerID, ses, ag, &post)
	})
	if err != nil {
		return model.Message{}, err
	}
	post.run()
	Publish(ctx, a.OwnerID, PushMessage, model.WireMessage(m))
	Wake()
	return m, nil
}

func SuperReply(ctx context.Context, a model.Actor, text string) (model.Message, error) {
	if a.Kind != model.AuthorSuper {
		return model.Message{}, errs.ErrForbidden
	}
	var m model.Message
	err := model.Atomic(ctx, func(tx *model.Queries) error {
		chatID, err := resolveChatID(ctx, tx, a.OwnerID, a.SessionID)
		if err != nil {
			return err
		}
		m, err = appendSuper(ctx, tx, model.Message{OwnerID: a.OwnerID, ChatID: chatID, AuthorKind: model.AuthorSuper, AuthorID: a.ID, Kind: model.MessageChat, Text: text})
		return err
	})
	if err == nil {
		Publish(ctx, a.OwnerID, PushMessage, model.WireMessage(m))
	}
	return m, err
}

func chatBusy(ctx context.Context, tx *model.Queries, ses model.Session) (bool, error) {
	if ses.Live && ses.State == protocol.SessionBusy {
		return true, nil
	}
	return tx.HasActiveInput(ctx, ses.ID)
}

func ensureDefaultChat(ctx context.Context, tx *model.Queries, ownerID, agentID string) (model.Chat, error) {
	c, err := tx.DefaultChat(ctx, ownerID)
	if !errors.Is(err, sql.ErrNoRows) {
		return c, err
	}
	return createChat(ctx, tx, ownerID, agentID, "")
}

func createChat(ctx context.Context, tx *model.Queries, ownerID, agentID, title string) (model.Chat, error) {
	now := clock()
	c := model.Chat{ID: model.NewIDAt(model.PrefixChat, now), OwnerID: ownerID, Title: title, CreatedAt: now, UpdatedAt: now}
	if agentID != "" {
		ses, err := newChatSession(ctx, tx, agentID)
		if err != nil {
			return model.Chat{}, err
		}
		c.SessionID = ses.ID
	}
	return c, tx.CreateChat(ctx, model.CreateChatParams(c))
}

func ensureChatSession(ctx context.Context, tx *model.Queries, chat *model.Chat, agentID string) (model.Session, error) {
	if chat.SessionID != "" {
		ses, err := tx.GetSession(ctx, chat.SessionID)
		if err == nil {
			if ses.AgentID == agentID {
				return ses, nil
			}
		} else if !errors.Is(err, sql.ErrNoRows) {
			return model.Session{}, err
		}
	}
	ses, err := newChatSession(ctx, tx, agentID)
	if err != nil {
		return model.Session{}, err
	}
	chat.SessionID = ses.ID
	return ses, tx.BindChatSession(ctx, ses.ID, chat.ID)
}

func newChatSession(ctx context.Context, tx *model.Queries, agentID string) (model.Session, error) {
	now := clock()
	ses := model.Session{ID: model.NewIDAt(model.PrefixSession, now), AgentID: agentID, State: model.SessionStopped, UpdatedAt: now}
	return ses, tx.SaveSession(ctx, model.SaveSessionParams(ses))
}

func sessionChat(ctx context.Context, tx *model.Queries, ownerID, sessionID string) (model.Chat, error) {
	if sessionID != "" {
		c, err := tx.GetChatBySession(ctx, sessionID)
		if !errors.Is(err, sql.ErrNoRows) {
			return c, err
		}
	}
	return tx.DefaultChat(ctx, ownerID)
}

func resolveChatID(ctx context.Context, tx *model.Queries, ownerID, sessionID string) (string, error) {
	c, err := sessionChat(ctx, tx, ownerID, sessionID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return c.ID, err
}

func appendSuper(ctx context.Context, tx *model.Queries, m model.Message) (model.Message, error) {
	m.CreatedAt = clock()
	m.ID = model.NewIDAt(model.PrefixMessage, m.CreatedAt)
	return tx.AppendMessage(ctx, m)
}

func superEvent(ctx context.Context, tx *model.Queries, ses model.Session, ev protocol.Event, post *afterCommit) error {
	var (
		author   model.AuthorKind
		authorID string
		kind     model.MessageKind
		text     string
	)
	switch u := ev.Update.(type) {
	case acp.SessionUpdateCustom:
		if protocol.LifecycleKind(u.SessionUpdate) == protocol.LifecycleReset {
			author, kind, text = model.AuthorSystem, model.MessageSessionReset, "New session started."
		}
	case acp.SessionUpdateAgentMessage:
		author, authorID, kind, text = model.AuthorSuper, ses.AgentID, model.MessageChat, strings.TrimSpace(protocol.Text(u.Content.Or(nil)))
	}
	if text == "" {
		return nil
	}
	ag, err := tx.GetAgent(ctx, ses.AgentID)
	if err != nil {
		return err
	}
	m, err := tx.GetMachine(ctx, ag.MachineID)
	if err != nil {
		return err
	}
	chat, err := sessionChat(ctx, tx, m.OwnerID, ses.ID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	msg, err := appendSuper(ctx, tx, model.Message{OwnerID: m.OwnerID, ChatID: chat.ID, AuthorKind: author, AuthorID: authorID, Kind: kind, Text: text})
	if err != nil {
		return err
	}
	if chat.ID != "" {
		chat.UpdatedAt = clock()
		if err := tx.TouchChat(ctx, chat.UpdatedAt, chat.ID); err != nil {
			return err
		}
		if err := queueChatPush(ctx, tx, chat, post); err != nil {
			return err
		}
	}
	post.add(func() { Publish(context.WithoutCancel(ctx), m.OwnerID, PushMessage, model.WireMessage(msg)) })
	return nil
}

func taskFinished(ctx context.Context, tx *model.Queries, j model.Task, ag model.Agent, post *afterCommit) error {
	if j.WorkflowID != "" {
		post.add(func() { WakeWorkflow(j.WorkflowID) })
	}
	mode := finishMode(j)
	if mode == "" {
		return nil
	}
	head := fmt.Sprintf("[task %s] agent %s: %s", taskTag(j), ag.Name, j.State)
	var b strings.Builder
	b.WriteString(head)
	if j.Error != "" {
		b.WriteString("\nerror: ")
		b.WriteString(j.Error)
	}
	if j.Result != "" {
		b.WriteString("\nresult:\n")
		b.WriteString(j.Result)
	}
	text := b.String()
	if mode == protocol.ModeNote {
		text = clip(text, noteClip)
	}
	return toSuper(ctx, tx, model.Message{OwnerID: j.OwnerID, ChatID: j.ChatID, Text: head, Payload: model.MessagePayload{Update: taskChild(j, ag.Name)}}, text, mode, post)
}

// taskChild reports the state of task j to the chat of the super agent.
func taskChild(j model.Task, agent string) acp.SessionUpdate {
	c := protocol.Child{Kind: protocol.ChildTask}
	if j.Number > 0 {
		c.Code = j.Code()
	}
	return protocol.ChildUpdate(j.ID, agent, c, protocol.ChildState(j.State, j.Error))
}

// toSuper tells the super agent text, or the text of note when text is
// empty, and shows note in the chat as a system message.
func toSuper(ctx context.Context, tx *model.Queries, note model.Message, text string, mode protocol.InputMode, post *afterCommit) error {
	if text == "" {
		text = note.Text
	}
	chatID, err := superInput(ctx, tx, note.OwnerID, note.ChatID, mode, text)
	if err != nil {
		return err
	}
	if chatID == "" {
		if chatID, err = resolveChatID(ctx, tx, note.OwnerID, ""); err != nil {
			return err
		}
	}
	note.ChatID, note.AuthorKind, note.Kind = chatID, model.AuthorSystem, model.MessageSystem
	msg, err := appendSuper(ctx, tx, note)
	if err != nil {
		return err
	}
	post.add(func() { Publish(context.WithoutCancel(ctx), msg.OwnerID, PushMessage, model.WireMessage(msg)) })
	if chatID != "" {
		chat, err := tx.GetChat(ctx, chatID)
		if err != nil {
			return err
		}
		return queueChatPush(ctx, tx, chat, post)
	}
	return nil
}

func superInput(ctx context.Context, tx *model.Queries, owner, chatID string, mode protocol.InputMode, text string) (string, error) {
	ag, err := tx.SuperAgent(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return chatID, nil
	}
	if err != nil {
		return "", err
	}
	var chat model.Chat
	if chatID != "" {
		chat, err = tx.GetChat(ctx, chatID)
	}
	if chatID == "" || errors.Is(err, sql.ErrNoRows) {
		chat, err = ensureDefaultChat(ctx, tx, owner, ag.ID)
	}
	if err != nil {
		return "", err
	}
	ses, err := ensureChatSession(ctx, tx, &chat, ag.ID)
	if err != nil {
		return "", err
	}
	now := clock()
	return chat.ID, tx.AddInput(ctx, model.AddInputParams{ID: model.NewIDAt(model.PrefixInput, now), SessionID: ses.ID, Mode: mode, Text: text, System: true, CreatedAt: now})
}

type afterCommit []func()

func (p *afterCommit) add(fn func()) { *p = append(*p, fn) }

func (p *afterCommit) run() {
	for _, fn := range *p {
		fn()
	}
}

func SuperMessages(ctx context.Context, a model.Actor, chatID string, since int64, limit int) ([]model.Message, error) {
	if err := requireManager(a); err != nil {
		return nil, err
	}
	if chatID != "" {
		return model.Read.ListChatMessages(ctx, a.OwnerID, chatID, since, model.Limit(limit))
	}
	return model.Read.ListMessages(ctx, a.OwnerID, since, model.Limit(limit))
}

func LatestSuperMessages(ctx context.Context, a model.Actor, chatID string, limit int) ([]model.Message, error) {
	if err := requireManager(a); err != nil {
		return nil, err
	}
	var msgs []model.Message
	var err error
	if chatID != "" {
		msgs, err = model.Read.LatestChatMessages(ctx, a.OwnerID, chatID, model.Limit(limit))
	} else {
		msgs, err = model.Read.LatestMessages(ctx, a.OwnerID, model.Limit(limit))
	}
	slices.Reverse(msgs)
	return msgs, err
}
