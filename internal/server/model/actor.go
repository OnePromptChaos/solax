package model

import (
	"fmt"
	"time"

	"github.com/austiecodes/solax/pkg/protocol"
)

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

// SessionSubject returns the stable auth token subject for a runtime session:
// the bot ID for bot sessions, or "direct:<machine_id>:<runtime>" for direct
// runtime sessions.
func SessionSubject(kind protocol.TargetKind, botID, machineID string, runtime protocol.Kind) string {
	if kind == protocol.TargetBot && botID != "" {
		return botID
	}
	return fmt.Sprintf("direct:%s:%s", machineID, runtime)
}
