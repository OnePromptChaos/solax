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
	"github.com/austiecodes/solax/pkg/acp/v2/optional"
	"github.com/austiecodes/solax/pkg/protocol"
)

func DefaultSuperChat(ctx context.Context, a model.Actor) (protocol.Chat, error) {
	if err := requireManager(a); err != nil {
		return protocol.Chat{}, err
	}
	var out protocol.Chat
	err := model.Atomic(ctx, func(tx *model.Queries) error {
		ag, err := tx.OwnerSuperAgent(ctx, a.OwnerID)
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
		ag, err := tx.OwnerSuperAgent(ctx, a.OwnerID)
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

func sendToSuperChat(ctx context.Context, tx *model.Queries, a model.Actor, chatID, text string, images []acp.ContentBlockImage, mode protocol.InputMode, targetID string, post *afterCommit) (model.Message, error) {
	if err := requireHuman(a); err != nil {
		return model.Message{}, err
	}
	text = strings.TrimSpace(text)
	if text == "" && len(images) == 0 {
		return model.Message{}, fmt.Errorf("%w: empty message", errs.ErrInvalid)
	}
	switch mode {
	case "", protocol.ModeFollowUp, protocol.ModeSteer:
	default:
		return model.Message{}, fmt.Errorf("%w: mode %q: want follow_up or steer", errs.ErrInvalid, mode)
	}
	ag, err := tx.OwnerSuperAgent(ctx, a.OwnerID)
	if errors.Is(err, sql.ErrNoRows) {
		return model.Message{}, fmt.Errorf("no Super Agent is set up: %w", errs.ErrNotFound)
	}
	if err != nil {
		return model.Message{}, err
	}
	chat, err := tx.GetOwnedChat(ctx, a.OwnerID, chatID)
	if err != nil {
		return model.Message{}, err
	}
	ses, err := ensureChatSession(ctx, tx, &chat, ag.ID)
	if err != nil {
		return model.Message{}, err
	}
	busy, err := chatBusy(ctx, tx, ses)
	if err != nil {
		return model.Message{}, err
	}
	inMode := protocol.ModePrompt
	if busy {
		inMode = protocol.ModeFollowUp
		if mode == protocol.ModeSteer {
			inMode = protocol.ModeSteer
		}
	}
	now := clock()
	label := promptLabel(text, images)
	m := model.Message{
		ID: model.NewIDAt(model.PrefixMessage, now), OwnerID: a.OwnerID, ChatID: chat.ID, AuthorKind: a.Kind, AuthorID: a.ID, Kind: model.MessageChat, Text: label, CreatedAt: now,
	}
	input := text
	blocks := promptContent(text, images)
	if len(blocks) > 0 {
		m.Payload.Update = protocol.UserMessageBlocks(m.ID, blocks)
	}
	if targetID != "" {
		target, err := tx.GetPublicSession(ctx, a.OwnerID, targetID)
		if err != nil {
			return model.Message{}, err
		}
		if target.ReadOnly || target.Kind != "task" || target.ParentID != protocol.PublicSessionID("chat", chat.ID) {
			return model.Message{}, fmt.Errorf("%w: only this chat's own tasks can receive a follow-up through Super", errs.ErrForbidden)
		}
		var u acp.SessionUpdateUserMessage
		if len(blocks) > 0 {
			u = protocol.UserMessageBlocks(m.ID, blocks).(acp.SessionUpdateUserMessage)
		} else {
			u = protocol.UserMessage(m.ID, text).(acp.SessionUpdateUserMessage)
		}
		var meta acp.Meta
		if err := meta.Set(protocol.ACPTargetKey, protocol.ACPTarget{SessionID: target.ID}); err != nil {
			return model.Message{}, err
		}
		u.Meta = optional.Of(meta)
		m.Payload.Update = u
		if text != "" {
			input = fmt.Sprintf("[task %s]\n%s", target.ObjectID, text)
		} else {
			input = fmt.Sprintf("[task %s]", target.ObjectID)
		}
	}
	if err := permitCommand(ctx, tx, ag, ses.ID, input); err != nil {
		return model.Message{}, err
	}
	if chat.Title == "" && !strings.HasPrefix(label, "/") {
		chat.Title = chatTitle(label)
	}
	chat.UpdatedAt = now
	if err := tx.UpdateChat(ctx, chat.Title, chat.UpdatedAt, chat.ID); err != nil {
		return model.Message{}, err
	}
	m, err = tx.AppendMessage(ctx, m)
	if err != nil {
		return model.Message{}, err
	}
	if err := tx.AddInput(ctx, model.AddInputParams{
		ID: model.NewIDAt(model.PrefixInput, now), SessionID: ses.ID, Mode: inMode, Author: a.Kind, Text: input, BlocksJSON: imageBlocks(images), MessageID: m.ID, CreatedAt: now,
	}); err != nil {
		return model.Message{}, err
	}
	if err := queueSessionInputsFor(ctx, tx, a.OwnerID, ses, ag, post); err != nil {
		return model.Message{}, err
	}
	post.add(Wake)
	return m, nil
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
			if ses.AgentID == agentID && ses.TaskID == "" {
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
	c, err := tx.GetChatBySession(ctx, sessionID)
	if err == nil && c.OwnerID != ownerID {
		return model.Chat{}, errs.ErrNotFound
	}
	return c, err
}

func SuperParent(ctx context.Context, tx *model.Queries, a model.Actor) (string, error) {
	if a.Kind != model.AuthorSuper {
		return "", errs.ErrForbidden
	}
	id, err := parentChatID(ctx, tx, a)
	if err != nil {
		return "", err
	}
	return protocol.PublicSessionID("chat", id), nil
}

func parentChatID(ctx context.Context, tx *model.Queries, a model.Actor) (string, error) {
	if a.Kind != model.AuthorSuper {
		return "", nil
	}
	if a.SessionID == "" {
		return "", errs.ErrForbidden
	}
	chat, err := sessionChat(ctx, tx, a.OwnerID, a.SessionID)
	if err != nil {
		return "", err
	}
	super, err := tx.OwnerSuperAgent(ctx, a.OwnerID)
	if err != nil {
		return "", err
	}
	ses, err := tx.GetSession(ctx, a.SessionID)
	if err != nil {
		return "", err
	}
	if ses.AgentID != a.ID || super.ID != a.ID {
		return "", errs.ErrForbidden
	}
	return chat.ID, nil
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
		payload  model.MessagePayload
	)
	switch u := ev.Update.(type) {
	case acp.SessionUpdateCustom:
		if protocol.LifecycleKind(u.SessionUpdate) == protocol.LifecycleReset {
			author, kind, text = model.AuthorSystem, model.MessageSessionReset, "New session started."
		}
	case acp.SessionUpdateAgentMessage:
		author, authorID, kind, text = model.AuthorSuper, ses.AgentID, model.MessageChat, strings.TrimSpace(protocol.Text(u.Content.Or(nil)))
		payload.Update = u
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
	_, err = appendSuper(ctx, tx, model.Message{OwnerID: m.OwnerID, ChatID: chat.ID, AuthorKind: author, AuthorID: authorID, Kind: kind, Text: text, Payload: payload})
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
	return taskReport(ctx, tx, j, cmp.Or(j.Error, j.Result, head), text, mode, post)
}

func taskReport(ctx context.Context, tx *model.Queries, j model.Task, content, reminder string, mode protocol.InputMode, post *afterCommit) error {
	child := protocol.Child{Kind: protocol.ChildTask, State: string(j.State)}
	if j.Number > 0 {
		child.Code = j.Code()
	}
	return report(ctx, tx, model.Message{OwnerID: j.OwnerID, ChatID: j.ChatID, Text: content}, j.ID, child, reminder, mode, post)
}

func report(ctx context.Context, tx *model.Queries, note model.Message, childID string, child protocol.Child, reminder string, mode protocol.InputMode, post *afterCommit) error {
	if note.ChatID == "" {
		return nil
	}
	if reminder != "" {
		if _, err := superInput(ctx, tx, note.OwnerID, note.ChatID, mode, reminder); err != nil {
			return err
		}
	}
	note.AuthorKind, note.Kind = model.AuthorSystem, model.MessageSystem
	note.CreatedAt = clock()
	note.ID = model.NewIDAt(model.PrefixMessage, note.CreatedAt)
	var meta acp.Meta
	if err := meta.Set(protocol.ACPChildKey, child); err != nil {
		return err
	}
	note.Payload.Update = acp.SessionUpdateSessionMessage{
		MessageID:          acp.MessageID(note.ID),
		SenderSessionID:    optional.Of(acp.SessionID(protocol.PublicSessionID(string(child.Kind), childID))),
		RecipientSessionID: optional.Of(acp.SessionID(protocol.PublicSessionID("chat", note.ChatID))),
		SenderMessageID:    optional.Of(acp.MessageID("report/" + note.ID)),
		Content:            optional.Of([]acp.ContentBlock{acp.ContentBlockText{Text: note.Text}}),
		Meta:               optional.Of(meta),
	}
	if _, err := tx.AppendMessage(ctx, note); err != nil {
		return err
	}
	chat, err := tx.GetOwnedChat(ctx, note.OwnerID, note.ChatID)
	if err != nil {
		return err
	}
	return queueChatPush(ctx, tx, chat, post)
}

func superInput(ctx context.Context, tx *model.Queries, owner, chatID string, mode protocol.InputMode, text string) (string, error) {
	ag, err := tx.OwnerSuperAgent(ctx, owner)
	if errors.Is(err, sql.ErrNoRows) {
		return chatID, nil
	}
	if err != nil {
		return "", err
	}
	var chat model.Chat
	if chatID != "" {
		chat, err = tx.GetOwnedChat(ctx, owner, chatID)
	} else {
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
