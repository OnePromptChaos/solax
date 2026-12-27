package service_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/austiecodes/solax/internal/auth"
	"github.com/austiecodes/solax/internal/errs"
	"github.com/austiecodes/solax/internal/server/model"
	"github.com/austiecodes/solax/pkg/protocol"
)

func TestListWorkspaceFilesAuthorizationAndValidation(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t)

	agent := model.Actor{Kind: model.AuthorDelegate, ID: "bot_1", OwnerID: e.owner.ID}
	otherOwner := model.Actor{Kind: model.AuthorHuman, ID: "cli_2", OwnerID: "own_other"}

	tok1, _ := auth.NewToken(auth.PrefixMachine)
	approved, err := e.svc.RegisterMachine(ctx, e.human, "mac", auth.Hash(tok1))
	if err != nil {
		t.Fatal(err)
	}
	tok2, _ := auth.NewToken(auth.PrefixMachine)
	pending, err := e.svc.EnrollMachine(ctx, "pending", auth.Hash(tok2))
	if err != nil {
		t.Fatal(err)
	}

	if _, err := e.svc.ListWorkspaceFiles(ctx, agent, approved.ID, protocol.WorkspaceFilesRequest{Path: "/repo"}); !errors.Is(err, errs.ErrForbidden) {
		t.Fatalf("agent err = %v, want ErrForbidden", err)
	}
	if _, err := e.svc.ListWorkspaceFiles(ctx, otherOwner, approved.ID, protocol.WorkspaceFilesRequest{Path: "/repo"}); !errors.Is(err, errs.ErrNotFound) {
		t.Fatalf("other owner err = %v, want ErrNotFound", err)
	}
	if _, err := e.svc.ListWorkspaceFiles(ctx, e.human, pending.ID, protocol.WorkspaceFilesRequest{Path: "/repo"}); !errors.Is(err, errs.ErrForbidden) {
		t.Fatalf("pending machine err = %v, want ErrForbidden", err)
	}
	for _, req := range []protocol.WorkspaceFilesRequest{
		{Path: "relative"},
		{Path: "/repo", Limit: -1},
		{Path: "/repo", Query: strings.Repeat("q", 1025)},
		{Path: "/repo", Query: "bad\nquery"},
	} {
		if _, err := e.svc.ListWorkspaceFiles(ctx, e.human, approved.ID, req); !errors.Is(err, errs.ErrInvalid) {
			t.Fatalf("req %+v: err = %v, want ErrInvalid", req, err)
		}
	}
	if _, err := e.svc.ListWorkspaceFiles(ctx, e.human, approved.ID, protocol.WorkspaceFilesRequest{Path: "~/repo"}); !errors.Is(err, errs.ErrUnavailable) {
		t.Fatalf("offline machine err = %v, want ErrUnavailable", err)
	}
}
