package main

import (
	"bytes"
	"os"
	"testing"
)

func TestSchemaMatchesMigrations(t *testing.T) {
	got, err := schema(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("../../../schema.sql")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatal("schema.sql is stale. Run go generate ./internal/server/model")
	}
}
