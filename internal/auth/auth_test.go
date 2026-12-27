package auth

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/austiecodes/solax/internal/errs"
	"github.com/austiecodes/solax/internal/server/model"
)

func TestAgentTokenRoundTrip(t *testing.T) {
	a := New(nil, []byte("test-secret"))
	ctx := context.Background()

	token, err := a.IssueToken(ctx, model.TokenRequest{
		OwnerID:   "own_1",
		Subject:   "agt_1",
		SessionID: "ses_1",
		Task:      "tsk_1",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(token, PrefixAgent) {
		t.Fatalf("token %q lacks prefix %q", token, PrefixAgent)
	}
	cl, err := a.Verify(ctx, token)
	if err != nil {
		t.Fatal(err)
	}
	if cl.Kind != KindAgent || cl.Subject != "agt_1" || cl.Task != "tsk_1" || cl.SessionID != "ses_1" {
		t.Fatalf("claims = %+v", cl)
	}
	if cl.Expires.IsZero() || !cl.Expires.After(time.Now()) {
		t.Fatalf("expiry = %v, want a future time", cl.Expires)
	}
	if actor := cl.Actor(); actor.Kind != model.AuthorAgent || actor.Kind.CanDelegate() {
		t.Fatalf("worker actor = %+v", actor)
	}
}

func TestDelegateToken(t *testing.T) {
	a := New(nil, []byte("test-secret"))
	ctx := t.Context()
	r := model.TokenRequest{
		OwnerID: "owner", Task: "task", SessionID: "session",
		Delegate: true, TokenEpoch: 17,
	}
	for _, subject := range []string{"bot_1", "agt_1", "direct:mch_1:claude"} {
		r.Subject = subject
		for _, ttl := range []time.Duration{0, time.Minute} {
			r.TTL = ttl
			before := time.Now()
			token, err := a.IssueToken(ctx, r)
			if err != nil {
				t.Fatal(err)
			}
			cl, err := a.Verify(ctx, token)
			if err != nil {
				t.Fatal(err)
			}
			if ttl == 0 {
				ttl = sessionTTL
			}
			if !cl.Delegate || cl.Expires.Before(before.Add(ttl)) || cl.Expires.After(time.Now().Add(ttl)) {
				t.Fatalf("delegate claims = %+v", cl)
			}
			want := model.Actor{
				Kind: model.AuthorDelegate, OwnerID: r.OwnerID, ID: r.Subject, TaskID: r.Task,
				SessionID: r.SessionID, TokenEpoch: r.TokenEpoch,
			}
			if actor := cl.Actor(); actor != want || !actor.Kind.CanDelegate() {
				t.Fatalf("actor = %+v, want %+v", actor, want)
			}
		}
	}
}

func TestInvalidDelegateBinding(t *testing.T) {
	a := New(nil, []byte("test-secret"))
	for _, edit := range []func(*model.TokenRequest){
		func(r *model.TokenRequest) { r.OwnerID = "" },
		func(r *model.TokenRequest) { r.Subject = "" },
		func(r *model.TokenRequest) { r.Task = "" },
		func(r *model.TokenRequest) { r.SessionID = "" },
		func(r *model.TokenRequest) { r.TokenEpoch = -1 },
	} {
		r := model.TokenRequest{OwnerID: "o", Subject: "a", Task: "t", SessionID: "s", Delegate: true}
		edit(&r)
		if _, err := a.IssueToken(t.Context(), r); !errors.Is(err, errs.ErrInvalid) {
			t.Errorf("invalid delegate %+v: %v", r, err)
		}
	}
}

func TestAgentTokenTampered(t *testing.T) {
	a := New(nil, []byte("test-secret"))
	otherAuth := New(nil, []byte("other-secret"))
	ctx := context.Background()
	token, err := a.IssueToken(ctx, model.TokenRequest{Subject: "agt_1", Task: "tsk_1"})
	if err != nil {
		t.Fatal(err)
	}
	body := strings.TrimPrefix(token, PrefixAgent)
	payload, sig, _ := strings.Cut(body, ".")

	forged := PrefixAgent + payload[:len(payload)-1] + "A." + sig
	if _, err := a.Verify(ctx, forged); err == nil {
		t.Fatal("a forged claims part was accepted")
	}
	other, err := otherAuth.IssueToken(ctx, model.TokenRequest{Subject: "agt_1"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.Verify(ctx, other); err == nil {
		t.Fatal("a token of another secret was accepted")
	}
}

func TestAgentTokenExpired(t *testing.T) {
	a := New(nil, []byte("test-secret"))
	token, err := a.IssueToken(context.Background(), model.TokenRequest{Subject: "agt_1", TTL: time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(5 * time.Millisecond)
	if _, err := a.Verify(context.Background(), token); err == nil {
		t.Fatal("an expired token was accepted")
	}
}

func TestIssueWithoutSecret(t *testing.T) {
	a := New(nil, nil)
	if _, err := a.IssueToken(context.Background(), model.TokenRequest{}); err != errs.ErrUnavailable {
		t.Fatalf("err = %v, want ErrUnavailable", err)
	}
}
