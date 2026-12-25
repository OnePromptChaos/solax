package agy

import (
	"context"
	"database/sql"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

var defaultTitleRetryDelays = []time.Duration{0, 2 * time.Second, 6 * time.Second}

func (s *session) startTitleLookupLocked(convID string) {
	if s.closing || s.titleDone || s.titleChecking || convID == "" || s.titleLookup == nil {
		return
	}
	s.titleChecking = true
	s.titleGen++
	gen := s.titleGen
	tctx, cancel := context.WithCancel(context.Background())
	s.titleCancel = cancel
	s.bgWG.Add(1)
	go s.runTitleLookup(tctx, cancel, gen, convID)
}

func (s *session) runTitleLookup(ctx context.Context, cancel context.CancelFunc, gen uint64, convID string) {
	defer s.bgWG.Done()
	defer cancel()
	defer func() {
		s.mu.Lock()
		if s.titleGen == gen {
			s.titleChecking = false
			s.titleCancel = nil
		}
		s.mu.Unlock()
	}()

	for _, delay := range s.titleRetryDelays {
		if delay > 0 {
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
		}
		qctx, qcancel := context.WithTimeout(ctx, 2*time.Second)
		title, err := s.titleLookup(qctx, convID)
		qcancel()
		if ctx.Err() != nil {
			return
		}
		if err != nil || strings.TrimSpace(title) == "" {
			continue
		}
		s.mu.Lock()
		if s.closing || s.titleGen != gen || s.ref.NativeID != convID {
			s.mu.Unlock()
			return
		}
		ev, emit := s.dec.NoteTitle(title)
		s.titleDone = true
		s.mu.Unlock()
		if emit {
			s.em.Emit(ev)
		}
		return
	}
}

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
