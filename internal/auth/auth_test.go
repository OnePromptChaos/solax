package auth

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/austiecodes/solax/internal/errs"
	"github.com/austiecodes/solax/internal/server/model"
)

func withSecret(t *testing.T, s string) {
	old := secret
	SetSecret([]byte(s))
	t.Cleanup(func() { SetSecret(old) })
}

func TestAgentTokenRoundTrip(t *testing.T) {
	withSecret(t, "test-secret")
	ctx := context.Background()

	token, err := IssueToken(ctx, model.TokenRequest{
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
	cl, err := Verify(ctx, token)
	if err != nil {
		t.Fatal(err)
	}
	if cl.Kind != KindAgent || cl.Subject != "agt_1" || cl.Task != "tsk_1" || cl.SessionID != "ses_1" {
		t.Fatalf("claims = %+v", cl)
	}
	if cl.Expires.IsZero() || !cl.Expires.After(time.Now()) {
		t.Fatalf("expiry = %v, want a future time", cl.Expires)
	}
	if a := cl.Actor(); a.Kind != model.AuthorAgent || a.Kind.CanDelegate() {
		t.Fatalf("worker actor = %+v", a)
	}
}

func TestDelegateToken(t *testing.T) {
	withSecret(t, "test-secret")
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
			token, err := IssueToken(ctx, r)
			if err != nil {
				t.Fatal(err)
			}
			cl, err := Verify(ctx, token)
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
			if a := cl.Actor(); a != want || !a.Kind.CanDelegate() {
				t.Fatalf("actor = %+v, want %+v", a, want)
			}
		}
	}
}

func TestInvalidDelegateBinding(t *testing.T) {
	withSecret(t, "test-secret")
	for _, edit := range []func(*model.TokenRequest){
		func(r *model.TokenRequest) { r.OwnerID = "" },
		func(r *model.TokenRequest) { r.Subject = "" },
		func(r *model.TokenRequest) { r.Task = "" },
		func(r *model.TokenRequest) { r.SessionID = "" },
		func(r *model.TokenRequest) { r.TokenEpoch = -1 },
	} {
		r := model.TokenRequest{OwnerID: "o", Subject: "a", Task: "t", SessionID: "s", Delegate: true}
		edit(&r)
		if _, err := IssueToken(t.Context(), r); !errors.Is(err, errs.ErrInvalid) {
			t.Errorf("invalid delegate %+v: %v", r, err)
		}
	}
}

func TestAgentTokenTampered(t *testing.T) {
	withSecret(t, "test-secret")
	ctx := context.Background()
	token, err := IssueToken(ctx, model.TokenRequest{Subject: "agt_1", Task: "tsk_1"})
	if err != nil {
		t.Fatal(err)
	}
	body := strings.TrimPrefix(token, PrefixAgent)
	payload, sig, _ := strings.Cut(body, ".")

	forged := PrefixAgent + payload[:len(payload)-1] + "A." + sig
	if _, err := Verify(ctx, forged); err == nil {
		t.Fatal("a forged claims part was accepted")
	}
	SetSecret([]byte("other-secret"))
	other, err := IssueToken(ctx, model.TokenRequest{Subject: "agt_1"})
	SetSecret([]byte("test-secret"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Verify(ctx, other); err == nil {
		t.Fatal("a token of another secret was accepted")
	}
}

func TestAgentTokenExpired(t *testing.T) {
	withSecret(t, "test-secret")
	token, err := IssueToken(context.Background(), model.TokenRequest{Subject: "agt_1", TTL: time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(5 * time.Millisecond)
	if _, err := Verify(context.Background(), token); err == nil {
		t.Fatal("an expired token was accepted")
	}
}

func TestLegacySuperTokensAreRejected(t *testing.T) {
	withSecret(t, "test-secret")
	for _, expiry := range []time.Time{{}, time.Now().Add(time.Hour)} {
		raw, err := json.Marshal(agentClaims{OwnerID: "o", Subject: "a", SessionID: "s", Super: true, Expires: expiry})
		if err != nil {
			t.Fatal(err)
		}
		body := base64.RawURLEncoding.EncodeToString(raw)
		if _, err := Verify(t.Context(), PrefixAgent+body+"."+mac(body)); !errors.Is(err, errs.ErrUnauthorized) {
			t.Fatalf("legacy token with expiry %v: %v", expiry, err)
		}
	}
}

func TestIssueWithoutSecret(t *testing.T) {
	withSecret(t, "")
	if _, err := IssueToken(context.Background(), model.TokenRequest{}); err != errs.ErrUnavailable {
		t.Fatalf("err = %v, want ErrUnavailable", err)
	}
}
