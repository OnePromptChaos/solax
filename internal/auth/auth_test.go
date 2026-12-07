package auth

import (
	"context"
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
		AgentID:   "agt_1",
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
}

func TestAgentTokenTampered(t *testing.T) {
	withSecret(t, "test-secret")
	ctx := context.Background()
	token, err := IssueToken(ctx, model.TokenRequest{AgentID: "agt_1", Task: "tsk_1"})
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
	other, err := IssueToken(ctx, model.TokenRequest{AgentID: "agt_1"})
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
	token, err := IssueToken(context.Background(), model.TokenRequest{AgentID: "agt_1", TTL: time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(5 * time.Millisecond)
	if _, err := Verify(context.Background(), token); err == nil {
		t.Fatal("an expired token was accepted")
	}
}

func TestSuperTokenNeverExpires(t *testing.T) {
	withSecret(t, "test-secret")
	ctx := context.Background()

	token, err := IssueToken(ctx, model.TokenRequest{
		OwnerID:   "own_1",
		AgentID:   "agt_super",
		SessionID: "ses_1",
		Super:     true,
	})
	if err != nil {
		t.Fatal(err)
	}
	cl, err := Verify(ctx, token)
	if err != nil {
		t.Fatal(err)
	}
	if !cl.Super || !cl.Expires.IsZero() {
		t.Fatalf("claims = %+v, want super with zero expiry", cl)
	}

	expiring, err := IssueToken(ctx, model.TokenRequest{
		AgentID: "agt_super",
		Super:   true,
		TTL:     time.Minute,
	})
	if err != nil {
		t.Fatal(err)
	}
	cl, err = Verify(ctx, expiring)
	if err != nil {
		t.Fatal(err)
	}
	if cl.Expires.IsZero() {
		t.Fatalf("explicit TTL on super token was ignored: %+v", cl)
	}
}

func TestIssueWithoutSecret(t *testing.T) {
	withSecret(t, "")
	if _, err := IssueToken(context.Background(), model.TokenRequest{}); err != errs.ErrUnavailable {
		t.Fatalf("err = %v, want ErrUnavailable", err)
	}
}
