package proc

import (
	"io"
	"os"
	"path/filepath"
	"strings"
)

type SessionDir struct {
	Path string
}

func NewSessionDir(stateDir, sessionID string) (SessionDir, error) {
	if stateDir == "" || sessionID == "" {
		return SessionDir{}, nil
	}
	p := filepath.Join(stateDir, sessionID)
	return SessionDir{Path: p}, os.MkdirAll(p, 0o700)
}

func (d SessionDir) WriteFile(name, content string) (path string, ok bool, err error) {
	if d.Path == "" {
		return "", false, nil
	}
	path = filepath.Join(d.Path, name)
	return path, true, os.WriteFile(path, []byte(content), 0o600)
}

type nopWriteCloser struct{ io.Writer }

func (nopWriteCloser) Close() error { return nil }

func (d SessionDir) Log() io.WriteCloser {
	if d.Path == "" {
		return nopWriteCloser{io.Discard}
	}
	f, err := os.OpenFile(filepath.Join(d.Path, "stderr.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return nopWriteCloser{io.Discard}
	}
	return f
}

func LastLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.LastIndexByte(s, '\n'); i >= 0 {
		return s[i+1:]
	}
	return s
}
