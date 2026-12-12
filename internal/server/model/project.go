package model

type SourceKind string

const (
	SourceLocal   SourceKind = "local"
	SourceManaged SourceKind = "managed"
)
