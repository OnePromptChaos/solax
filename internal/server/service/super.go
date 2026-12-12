package service

import (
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

func SendToSuper(ctx context.Context, a model.Actor, text string) (model.Message, error) {
	return SendToSuperChat(ctx, a, "", text, "")
}

func SuperChats(ctx context.Context, a model.Actor) ([]protocol.Chat, error) {
	if err := requireManager(a); err != nil {
		return nil, err
	}
	var out []protocol.Chat
	err := model.Snapshot(ctx, func(tx *sql.Tx) error {
		var err error
		out, err = listChatStates(ctx, tx, a.OwnerID)
		return err
	})
	if err != nil || len(out) > 0 {
		return out, err
	}
	err = model.Atomic(ctx, func(tx *sql.Tx) error {
		ag, err := superAgent(ctx, tx)
		if errors.Is(err, errs.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		if _, err := ensureDefaultChat(ctx, tx, a.OwnerID, ag.ID); err != nil {
			return err
		}
		out, err = listChatStates(ctx, tx, a.OwnerID)
		return err
	})
	return out, err
}

func listChatStates(ctx context.Context, db model.Querier, ownerID model.ID) ([]protocol.Chat, error) {
	chats, err := model.ListChats(ctx, db, ownerID, 200)
	if err != nil {
		return nil, err
	}
	out := make([]protocol.Chat, 0, len(chats))
	for _, c := range chats {
		ch, err := wireChatState(ctx, db, c)
		if err != nil {
			return nil, err
		}
		out = append(out, ch)
	}
	return out, nil
}

func CreateChat(ctx context.Context, a model.Actor, title string) (model.Chat, error) {
	if err := requireHuman(a); err != nil {
		return model.Chat{}, err
	}
	var c model.Chat
	err := model.Atomic(ctx, func(tx *sql.Tx) error {
		now := clock()
		c = model.Chat{
			ID: model.NewIDAt(model.PrefixChat, now), OwnerID: a.OwnerID, Title: chatTitle(title),
			CreatedAt: now, UpdatedAt: now,
		}
		ag, err := superAgent(ctx, tx)
		if errors.Is(err, errs.ErrNotFound) {
			return model.SaveChat(ctx, tx, c)
		}
		if err != nil {
			return err
		}
		_, err = ensureChatSession(ctx, tx, &c, ag.ID)
		return err
	})
	if err != nil {
		return model.Chat{}, err
	}
	Publish(ctx, a.OwnerID, PushChat, model.WireChat(c, false))
	return c, nil
}

func RenameChat(ctx context.Context, a model.Actor, chatID model.ID, title string) (protocol.Chat, error) {
	if err := requireHuman(a); err != nil {
		return protocol.Chat{}, err
	}
	title = strings.TrimSpace(firstLine(title))
	if title == "" || len([]rune(title)) > chatTitleMax {
		return protocol.Chat{}, fmt.Errorf("%w: chat title must have 1 to %d characters", errs.ErrInvalid, chatTitleMax)
	}
	var out protocol.Chat
	err := model.Atomic(ctx, func(tx *sql.Tx) error {
		c, err := model.GetChat(ctx, tx, chatID)
		if err != nil {
			return err
		}
		if err := owned(a, c.OwnerID); err != nil {
			return err
		}
		c.Title = title
		if err := model.SaveChat(ctx, tx, c); err != nil {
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

func wireChatState(ctx context.Context, db model.Querier, c model.Chat) (protocol.Chat, error) {
	out := model.WireChat(c, false)
	if c.SessionID == "" {
		return out, nil
	}
	ses, err := model.GetSession(ctx, db, c.SessionID)
	if errors.Is(err, errs.ErrNotFound) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	out.Busy, out.Queued, err = chatActivity(ctx, db, ses)
	return out, err
}

// chatActivity reports whether the agent works on a turn of the chat
// session, and whether inputs wait to start a turn.
func chatActivity(ctx context.Context, db model.Querier, ses model.Session) (busy, queued bool, err error) {
	sent, queued, err := model.ChatInputActivity(ctx, db, ses.ID)
	return ses.Live && (ses.State == protocol.SessionBusy || sent), queued, err
}

func queueChatUpdate(ctx context.Context, db model.Querier, ses model.Session, post *afterCommit) error {
	if ses.TaskID != "" {
		return nil
	}
	c, err := model.GetChatBySession(ctx, db, ses.ID)
	if errors.Is(err, errs.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	return queueChatPush(ctx, db, c, post)
}

func queueChatPush(ctx context.Context, db model.Querier, c model.Chat, post *afterCommit) error {
	out, err := wireChatState(ctx, db, c)
	if err != nil {
		return err
	}
	post.add(func() { Publish(context.WithoutCancel(ctx), c.OwnerID, PushChat, out) })
	return nil
}

func SendToSuperChat(ctx context.Context, a model.Actor, chatID model.ID, text string, mode protocol.InputMode) (model.Message, error) {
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
	err := model.Atomic(ctx, func(tx *sql.Tx) error {
		post = nil
		ag, err := superAgent(ctx, tx)
		if err != nil {
			return err
		}
		if chatID == "" {
			chat, err = ensureDefaultChat(ctx, tx, a.OwnerID, ag.ID)
		} else if chat, err = model.GetChat(ctx, tx, chatID); err == nil {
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
		if err := model.SaveChat(ctx, tx, chat); err != nil {
			return err
		}
		m, err = model.AppendMessage(ctx, tx, model.Message{
			ID: model.NewIDAt(model.PrefixMessage, now), OwnerID: a.OwnerID, ChatID: chat.ID, Author: a.Author(), Kind: model.MessageChat, Text: text, CreatedAt: now,
		})
		if err != nil {
			return err
		}
		if err := model.AddInput(ctx, tx, model.Input{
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
	err := model.Atomic(ctx, func(tx *sql.Tx) error {
		chatID, err := resolveChatID(ctx, tx, a.OwnerID, a.SessionID)
		if err != nil {
			return err
		}
		m, err = appendSuper(ctx, tx, model.Message{OwnerID: a.OwnerID, ChatID: chatID, Author: model.Author{Kind: model.AuthorSuper, ID: a.ID}, Kind: model.MessageChat, Text: text})
		return err
	})
	if err == nil {
		Publish(ctx, a.OwnerID, PushMessage, model.WireMessage(m))
	}
	return m, err
}

func chatBusy(ctx context.Context, tx *sql.Tx, ses model.Session) (bool, error) {
	if ses.Live && ses.State == protocol.SessionBusy {
		return true, nil
	}
	return model.HasActiveInput(ctx, tx, ses.ID)
}

func ensureDefaultChat(ctx context.Context, tx *sql.Tx, ownerID, agentID model.ID) (model.Chat, error) {
	c, err := model.DefaultChat(ctx, tx, ownerID)
	if !errors.Is(err, errs.ErrNotFound) {
		return c, err
	}
	now := clock()
	c = model.Chat{ID: model.NewIDAt(model.PrefixChat, now), OwnerID: ownerID, CreatedAt: now, UpdatedAt: now}
	_, err = ensureChatSession(ctx, tx, &c, agentID)
	return c, err
}

func ensureChatSession(ctx context.Context, tx *sql.Tx, chat *model.Chat, agentID model.ID) (model.Session, error) {
	if chat.SessionID != "" {
		ses, err := model.GetSession(ctx, tx, chat.SessionID)
		if err == nil {
			if ses.AgentID == agentID {
				return ses, nil
			}
		} else if !errors.Is(err, errs.ErrNotFound) {
			return model.Session{}, err
		}
	}
	now := clock()
	ses := model.Session{ID: model.NewIDAt(model.PrefixSession, now), AgentID: agentID, State: model.SessionStopped, UpdatedAt: now}
	if err := model.SaveSession(ctx, tx, ses); err != nil {
		return model.Session{}, err
	}
	chat.SessionID = ses.ID
	if err := model.SaveChat(ctx, tx, *chat); err != nil {
		return model.Session{}, err
	}
	return ses, nil
}

func sessionChat(ctx context.Context, db model.Querier, ownerID, sessionID model.ID) (model.Chat, error) {
	if sessionID != "" {
		c, err := model.GetChatBySession(ctx, db, sessionID)
		if !errors.Is(err, errs.ErrNotFound) {
			return c, err
		}
	}
	return model.DefaultChat(ctx, db, ownerID)
}

func resolveChatID(ctx context.Context, db model.Querier, ownerID, sessionID model.ID) (model.ID, error) {
	c, err := sessionChat(ctx, db, ownerID, sessionID)
	if errors.Is(err, errs.ErrNotFound) {
		return "", nil
	}
	return c.ID, err
}

func appendSuper(ctx context.Context, tx *sql.Tx, m model.Message) (model.Message, error) {
	m.CreatedAt = clock()
	m.ID = model.NewIDAt(model.PrefixMessage, m.CreatedAt)
	return model.AppendMessage(ctx, tx, m)
}

func superEvent(ctx context.Context, tx *sql.Tx, ses model.Session, ev protocol.Event, post *afterCommit) error {
	var (
		author model.Author
		kind   model.MessageKind
		text   string
	)
	switch u := ev.Update.Variant().(type) {
	case acp.SessionUpdateCustom:
		if protocol.LifecycleKind(u.SessionUpdate) == protocol.LifecycleReset {
			author, kind, text = model.Author{Kind: model.AuthorSystem}, model.MessageSessionReset, "New session started."
		}
	case acp.SessionUpdateAgentMessage:
		author, kind, text = model.Author{Kind: model.AuthorSuper, ID: ses.AgentID}, model.MessageChat, strings.TrimSpace(protocol.Text(u.Content.Or(nil)))
	}
	if text == "" {
		return nil
	}
	ag, err := model.GetAgent(ctx, tx, ses.AgentID)
	if err != nil {
		return err
	}
	m, err := model.GetMachine(ctx, tx, ag.MachineID)
	if err != nil {
		return err
	}
	chat, err := sessionChat(ctx, tx, m.OwnerID, ses.ID)
	if err != nil && !errors.Is(err, errs.ErrNotFound) {
		return err
	}
	msg, err := appendSuper(ctx, tx, model.Message{OwnerID: m.OwnerID, ChatID: chat.ID, Author: author, Kind: kind, Text: text})
	if err != nil {
		return err
	}
	if chat.ID != "" {
		chat.UpdatedAt = clock()
		if err := model.SaveChat(ctx, tx, chat); err != nil {
			return err
		}
		if err := queueChatPush(ctx, tx, chat, post); err != nil {
			return err
		}
	}
	post.add(func() { Publish(context.WithoutCancel(ctx), m.OwnerID, PushMessage, model.WireMessage(msg)) })
	return nil
}

func taskFinished(ctx context.Context, tx *sql.Tx, j model.Task, ag model.Agent, post *afterCommit) error {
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
	return toSuper(ctx, tx, model.Message{OwnerID: j.OwnerID, ChatID: j.ChatID, Text: head, Update: taskChild(j, ag.Name)}, text, mode, post)
}

// taskChild reports the state of task j to the chat of the super agent.
func taskChild(j model.Task, agent string) acp.SessionUpdate {
	c := protocol.Child{Kind: protocol.ChildTask}
	if j.Number > 0 {
		c.Code = j.Code()
	}
	return protocol.ChildUpdate(string(j.ID), agent, c, protocol.ChildState(j.State, j.Error))
}

// toSuper tells the super agent text, or the text of note when text is
// empty, and shows note in the chat as a system message.
func toSuper(ctx context.Context, tx *sql.Tx, note model.Message, text string, mode protocol.InputMode, post *afterCommit) error {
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
	note.ChatID, note.Author, note.Kind = chatID, model.Author{Kind: model.AuthorSystem}, model.MessageSystem
	msg, err := appendSuper(ctx, tx, note)
	if err != nil {
		return err
	}
	post.add(func() { Publish(context.WithoutCancel(ctx), msg.OwnerID, PushMessage, model.WireMessage(msg)) })
	if chatID != "" {
		chat, err := model.GetChat(ctx, tx, chatID)
		if err != nil {
			return err
		}
		return queueChatPush(ctx, tx, chat, post)
	}
	return nil
}

func superInput(ctx context.Context, tx *sql.Tx, owner, chatID model.ID, mode protocol.InputMode, text string) (model.ID, error) {
	ag, err := superAgent(ctx, tx)
	if errors.Is(err, errs.ErrNotFound) {
		return chatID, nil
	}
	if err != nil {
		return "", err
	}
	var chat model.Chat
	if chatID != "" {
		chat, err = model.GetChat(ctx, tx, chatID)
	}
	if chatID == "" || errors.Is(err, errs.ErrNotFound) {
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
	return chat.ID, model.AddInput(ctx, tx, model.Input{ID: model.NewIDAt(model.PrefixInput, now), SessionID: ses.ID, Mode: mode, Text: text, System: true, CreatedAt: now})
}

type afterCommit []func()

func (p *afterCommit) add(fn func()) { *p = append(*p, fn) }

func (p *afterCommit) run() {
	for _, fn := range *p {
		fn()
	}
}

func SuperMessages(ctx context.Context, a model.Actor, chatID model.ID, since int64, limit int) ([]model.Message, error) {
	if err := requireManager(a); err != nil {
		return nil, err
	}
	return model.ListMessages(ctx, model.ReadDB, a.OwnerID, chatID, since, limit)
}

func LatestSuperMessages(ctx context.Context, a model.Actor, chatID model.ID, limit int) ([]model.Message, error) {
	if err := requireManager(a); err != nil {
		return nil, err
	}
	return model.ListLatestMessages(ctx, model.ReadDB, a.OwnerID, chatID, limit)
}
