package model

import (
	"fmt"
	"time"

	"github.com/austiecodes/solax/pkg/protocol"
)

type AuthorKind string

const (
	AuthorHuman    AuthorKind = "human"
	AuthorAgent    AuthorKind = "agent"
	AuthorDelegate AuthorKind = "delegate"
	AuthorSystem   AuthorKind = "system"
	AuthorWorkflow AuthorKind = "workflow"
)

func (k AuthorKind) CanDelegate() bool {
	return k == AuthorDelegate
}

type Actor struct {
	Kind       AuthorKind
	ID         string
	OwnerID    string
	SessionID  string
	TaskID     string
	TokenEpoch int64
}

type TokenRequest struct {
	OwnerID    string
	Subject    string
	SessionID  string
	Task       string
	Delegate   bool
	TokenEpoch int64
	TTL        time.Duration
}

func SessionSubject(kind protocol.TargetKind, botID, machineID string, runtime protocol.Kind) string {
	if kind == protocol.TargetBot && botID != "" {
		return botID
	}
	return fmt.Sprintf("direct:%s:%s", machineID, runtime)
}
