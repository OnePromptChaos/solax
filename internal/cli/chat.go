package cli

import (
	"bufio"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"

	"github.com/spf13/cobra"

	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/client"
	"github.com/austiecodes/solax/pkg/protocol"
)

func chatCmd(g *globals) *cobra.Command {
	var chatID string
	var newChat bool
	cmd := &cobra.Command{
		Use:   "chat [message]",
		Short: T("Talk to the Super Agent (each input line is one message)"),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := g.client()
			if err != nil {
				return err
			}
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			view := chatView{out: cmd.OutOrStdout(), json: g.json}
			if !newChat && chatID != "" {
				view.root = acp.SessionID(protocol.PublicSessionID("chat", chatID))
			}
			h := client.ACPHandlers{Name: "solax-cli", Update: view.update}
			var lines <-chan chatLine
			pending := chatPrompt(strings.Join(args, " "))
			return follow(ctx, c, cmd.ErrOrStderr(), h, func(wire *client.ACP) error {
				id, err := view.open(ctx, wire, newChat)
				if err != nil {
					return err
				}
				for {
					if pending != nil {
						pending.SessionID = id
						if _, err := wire.Prompt(ctx, *pending); err != nil {
							if lines == nil || client.Retryable(err) {
								return err
							}
							fmt.Fprintln(cmd.ErrOrStderr(), T("send:"), err)
						}
						pending = nil
					}
					if lines == nil {
						lines = readChatLines(ctx, cmd.InOrStdin())
					}
					select {
					case <-wire.Done():
						return wire.Wait()
					case l, ok := <-lines:
						if !ok {
							return wire.Wait()
						}
						if l.err != nil {
							return l.err
						}
						pending = chatPrompt(l.text)
					}
				}
			})
		},
	}
	cmd.Flags().StringVar(&chatID, "chat", "", T("chat ID to talk in (default: main chat)"))
	cmd.Flags().BoolVar(&newChat, "new", false, T("start a new chat conversation"))
	return cmd
}

func chatPrompt(text string) *acp.PromptRequest {
	if strings.TrimSpace(text) == "" {
		return nil
	}
	req := protocol.Prompt(text, rand.Text())
	return &req
}

type chatLine struct {
	text string
	err  error
}

func readChatLines(ctx context.Context, in io.Reader) <-chan chatLine {
	lines := make(chan chatLine)
	go func() {
		defer close(lines)
		sc := bufio.NewScanner(in)
		sc.Buffer(nil, 8<<20)
		for sc.Scan() {
			select {
			case lines <- chatLine{text: sc.Text()}:
			case <-ctx.Done():
				return
			}
		}
		if err := sc.Err(); err != nil {
			select {
			case lines <- chatLine{err: err}:
			case <-ctx.Done():
			}
		}
	}()
	return lines
}

type chatView struct {
	out  io.Writer
	json bool

	mu   sync.Mutex
	root acp.SessionID
	high uint64
}

func (v *chatView) open(ctx context.Context, wire *client.ACP, fresh bool) (acp.SessionID, error) {
	v.mu.Lock()
	id, high := v.root, v.high
	v.mu.Unlock()
	if id != "" {
		req := acp.ResumeSessionRequest{SessionID: id, Cwd: "/"}
		if high > 0 || fresh {
			req.ReplayFrom = acp.ReplayFromStart{}
		}
		_, err := wire.Resume(ctx, req)
		return req.SessionID, err
	}
	if fresh {
		out, err := wire.New(ctx, acp.NewSessionRequest{Cwd: "/"})
		if err != nil {
			return "", fmt.Errorf(T("could not create a chat: %v"), err)
		}
		id = out.SessionID
	} else {
		chat, err := wire.DefaultChat(ctx)
		if err != nil {
			return "", err
		}
		if chat.ID != "" {
			id = acp.SessionID(protocol.PublicSessionID("chat", chat.ID))
		}
	}
	if id == "" {
		return "", errors.New(T("the server did not identify the chat"))
	}
	v.mu.Lock()
	v.root = id
	v.mu.Unlock()
	return id, nil
}

func (v *chatView) update(e protocol.Event) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if e.SessionID != v.root || e.Seq != 0 && e.Seq <= v.high {
		return
	}
	v.high = max(v.high, e.Seq)
	switch u := e.Update.(type) {
	case acp.SessionUpdateAgentMessage:
		if text := protocol.Text(u.Content.Or(nil)); !v.json && text != "" {
			fmt.Fprintf(v.out, "[%s] %s\n", T("super"), text)
		}
	case acp.SessionUpdateSessionMessage:
		if text := protocol.Text(u.Content.Or(nil)); !v.json && text != "" {
			fmt.Fprintf(v.out, "[%s] %s\n", u.SenderSessionID.Or(acp.SessionID(T("system"))), text)
		}
	case acp.SessionUpdateSubagentUpdate:
		if !v.json && !u.State.IsZero() {
			fmt.Fprintln(v.out, "  ·", childSummary(u))
		}
	case acp.SessionUpdateUserMessage:
	default:
		return
	}
	if v.json {
		printEvent(v.out, e, true, false)
	}
}
