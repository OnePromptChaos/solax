package auth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/austiecodes/solax/internal/errs"
	"github.com/austiecodes/solax/internal/server/model"
)

type Kind string

const (
	KindClient  Kind = "client"
	KindMachine Kind = "machine"
	KindAgent   Kind = "agent"
)

const (
	PrefixClient  = "sxc_"
	PrefixMachine = "sxm_"
	PrefixAgent   = "sxa_"
)

func NewToken(prefix string) (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return prefix + base64.RawURLEncoding.EncodeToString(b[:]), nil
}

func Hash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func KindOf(token string) (Kind, bool) {
	switch {
	case strings.HasPrefix(token, PrefixClient):
		return KindClient, true
	case strings.HasPrefix(token, PrefixMachine):
		return KindMachine, true
	case strings.HasPrefix(token, PrefixAgent):
		return KindAgent, true
	}
	return "", false
}

type Claims struct {
	Kind       Kind
	Subject    string
	OwnerID    string
	Delegate   bool
	TokenEpoch int64
	Task       string
	SessionID  string
	Expires    time.Time
}

func (c Claims) validDelegate() bool {
	return c.Kind == KindAgent && c.Delegate && c.Subject != "" && c.OwnerID != "" &&
		c.Task != "" && c.SessionID != "" && c.TokenEpoch >= 0 && !c.Expires.IsZero()
}

func (c Claims) Actor() model.Actor {
	a := model.Actor{ID: c.Subject, OwnerID: c.OwnerID, SessionID: c.SessionID, TaskID: c.Task, TokenEpoch: c.TokenEpoch}
	switch {
	case c.Kind == KindClient:
		a.Kind = model.AuthorHuman
	case c.validDelegate():
		a.Kind = model.AuthorDelegate
	default:
		a.Kind = model.AuthorAgent
	}
	return a
}

type Auth struct {
	store  *model.Store
	secret []byte
}

func New(store *model.Store, secret []byte) *Auth {
	return &Auth{store: store, secret: append([]byte(nil), secret...)}
}

func (a *Auth) Verify(ctx context.Context, token string) (Claims, error) {
	kind, ok := KindOf(token)
	if !ok {
		return Claims{}, errs.ErrUnauthorized
	}
	switch kind {
	case KindClient:
		return a.verifyClient(ctx, token)
	case KindMachine:
		return a.verifyMachine(ctx, token)
	default:
		return a.verifyAgent(token)
	}
}

func (a *Auth) CreateClient(ctx context.Context, ownerID, name string) (string, model.ClientToken, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", model.ClientToken{}, fmt.Errorf("%w: a token needs a name", errs.ErrInvalid)
	}
	if ownerID == "" {
		var err error
		if ownerID, err = a.store.Read.GetDefaultOwner(ctx); err != nil {
			return "", model.ClientToken{}, fmt.Errorf("no owner (run solax server init): %w", model.DBError(err))
		}
	}
	token, err := NewToken(PrefixClient)
	if err != nil {
		return "", model.ClientToken{}, err
	}
	ct, err := a.store.Write.CreateClient(ctx, model.CreateClientParams{
		ID:        model.NewID(model.PrefixClient),
		OwnerID:   ownerID,
		Name:      name,
		Hash:      Hash(token),
		CreatedAt: time.Now().UTC().Truncate(time.Millisecond),
	})
	if err != nil {
		return "", model.ClientToken{}, model.DBError(err)
	}
	return token, ct, nil
}

func (a *Auth) RevokeClient(ctx context.Context, id string) error {
	n, err := a.store.Write.RevokeClient(ctx, id)
	if err == nil && n == 0 {
		return errs.ErrNotFound
	}
	return model.DBError(err)
}

func (a *Auth) ListClients(ctx context.Context, ownerID string) ([]model.ClientToken, error) {
	if ownerID == "" {
		var err error
		if ownerID, err = a.store.Read.GetDefaultOwner(ctx); err != nil {
			return nil, model.DBError(err)
		}
	}
	return a.store.Read.ListClients(ctx, ownerID)
}

const sessionTTL = 6 * time.Hour

func (a *Auth) IssueToken(_ context.Context, r model.TokenRequest) (string, error) {
	ttl := r.TTL
	if ttl <= 0 {
		ttl = sessionTTL
	}
	return a.signAgent(Claims{
		Kind:       KindAgent,
		Subject:    r.Subject,
		OwnerID:    r.OwnerID,
		Delegate:   r.Delegate,
		TokenEpoch: r.TokenEpoch,
		Task:       r.Task,
		SessionID:  r.SessionID,
		Expires:    time.Now().Add(ttl),
	})
}

type agentClaims struct {
	Subject    string    `json:"a"`
	OwnerID    string    `json:"o"`
	Delegate   bool      `json:"d,omitempty"`
	TokenEpoch int64     `json:"v,omitempty"`
	Task       string    `json:"j,omitempty"`
	SessionID  string    `json:"e,omitempty"`
	Expires    time.Time `json:"x"`
}

func (a *Auth) signAgent(c Claims) (string, error) {
	if len(a.secret) == 0 {
		return "", errs.ErrUnavailable
	}
	if c.Delegate && !c.validDelegate() {
		return "", fmt.Errorf("%w: invalid delegate token binding", errs.ErrInvalid)
	}
	body, err := json.Marshal(agentClaims{
		Subject: c.Subject, OwnerID: c.OwnerID, Delegate: c.Delegate, TokenEpoch: c.TokenEpoch,
		Task: c.Task, SessionID: c.SessionID, Expires: c.Expires,
	})
	if err != nil {
		return "", err
	}
	payload := base64.RawURLEncoding.EncodeToString(body)
	return PrefixAgent + payload + "." + a.mac(payload), nil
}

func (a *Auth) mac(payload string) string {
	m := hmac.New(sha256.New, a.secret)
	m.Write([]byte(payload))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

const lastUsedEvery = time.Minute

func (a *Auth) verifyClient(ctx context.Context, token string) (Claims, error) {
	if a.store == nil {
		return Claims{}, errs.ErrUnauthorized
	}
	ct, err := a.store.Read.GetClientByHash(ctx, Hash(token))
	if errors.Is(err, sql.ErrNoRows) || (err == nil && ct.Revoked) {
		return Claims{}, errs.ErrUnauthorized
	}
	if err != nil {
		return Claims{}, err
	}
	if now := time.Now().UTC(); now.Sub(ct.LastUsed) > lastUsedEvery {
		_ = a.store.Write.TouchClient(ctx, now.Truncate(time.Millisecond), ct.ID)
	}
	return Claims{Kind: KindClient, Subject: ct.ID, OwnerID: ct.OwnerID}, nil
}

func (a *Auth) verifyMachine(ctx context.Context, token string) (Claims, error) {
	if a.store == nil {
		return Claims{}, errs.ErrUnauthorized
	}
	m, err := a.store.Read.GetMachineByTokenHash(ctx, Hash(token))
	if errors.Is(err, sql.ErrNoRows) {
		return Claims{}, errs.ErrUnauthorized
	}
	if err != nil {
		return Claims{}, err
	}
	switch m.State {
	case model.MachineApproved:
		return Claims{Kind: KindMachine, Subject: m.ID, OwnerID: m.OwnerID}, nil
	case model.MachinePending:
		return Claims{}, fmt.Errorf("%w: pending approval", errs.ErrForbidden)
	default:
		return Claims{}, fmt.Errorf("%w: machine revoked", errs.ErrForbidden)
	}
}

func (a *Auth) verifyAgent(token string) (Claims, error) {
	if len(a.secret) == 0 {
		return Claims{}, errs.ErrUnauthorized
	}
	payload, sig, ok := strings.Cut(strings.TrimPrefix(token, PrefixAgent), ".")
	if !ok || payload == "" || sig == "" {
		return Claims{}, errs.ErrUnauthorized
	}
	if !hmac.Equal([]byte(sig), []byte(a.mac(payload))) {
		return Claims{}, errs.ErrUnauthorized
	}
	body, err := base64.RawURLEncoding.DecodeString(payload)
	if err != nil {
		return Claims{}, errs.ErrUnauthorized
	}
	var c agentClaims
	if err := json.Unmarshal(body, &c); err != nil {
		return Claims{}, errs.ErrUnauthorized
	}
	if !c.Expires.After(time.Now()) {
		return Claims{}, errs.ErrUnauthorized
	}
	cl := Claims{
		Kind: KindAgent, Subject: c.Subject, OwnerID: c.OwnerID,
		Delegate: c.Delegate, TokenEpoch: c.TokenEpoch, Task: c.Task, SessionID: c.SessionID, Expires: c.Expires,
	}
	if cl.Delegate && !cl.validDelegate() {
		return Claims{}, errs.ErrUnauthorized
	}
	return cl, nil
}
