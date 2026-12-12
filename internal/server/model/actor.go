package model

import "time"

type Actor struct {
	Kind      AuthorKind
	ID        string
	OwnerID   string
	SessionID string
}

func (a Actor) Author() Author { return Author{Kind: a.Kind, ID: a.ID} }

type TokenRequest struct {
	OwnerID   string
	AgentID   string
	SessionID string
	Task      string
	Super     bool
	TTL       time.Duration
}
