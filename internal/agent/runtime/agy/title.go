package agy

import (
	"context"
	"database/sql"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	_ "modernc.org/sqlite"
)

// lookupConversationTitle reads the auto-generated conversation title from the
// local Antigravity CLI summary database in read-only mode.
func lookupConversationTitle(ctx context.Context, conversationID string) (string, error) {
	if strings.TrimSpace(conversationID) == "" {
		return "", nil
	}
	dbPath := conversationSummariesDBPath()
	if dbPath == "" {
		return "", nil
	}
	return queryConversationTitleDB(ctx, dbPath, conversationID)
}

func conversationSummariesDBPath() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".gemini", "antigravity-cli", "conversation_summaries.db")
}

func queryConversationTitleDB(ctx context.Context, dbPath, conversationID string) (string, error) {
	if _, err := os.Stat(dbPath); err != nil {
		return "", nil
	}
	q := url.Values{}
	q.Set("mode", "ro")
	q.Add("_pragma", "busy_timeout(500)")
	q.Add("_pragma", "query_only(1)")
	dsn := "file:" + dbPath + "?" + q.Encode()

	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return "", err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)

	var title string
	err = db.QueryRowContext(ctx, "SELECT title FROM conversation_summaries WHERE conversation_id = ? LIMIT 1", conversationID).Scan(&title)
	if err != nil {
		if err == sql.ErrNoRows {
			return "", nil
		}
		return "", err
	}
	title = strings.TrimSpace(title)
	if strings.EqualFold(title, "(untitled)") {
		return "", nil
	}
	return title, nil
}
