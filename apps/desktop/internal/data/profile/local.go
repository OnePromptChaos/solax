package profile

import (
	"errors"
	"net"
	"net/url"

	"github.com/austiecodes/solax/internal/localconfig"
)

const LocalName = "local"

var ErrNoLocal = errors.New(`no local setup: in a terminal, run "solax setup local"`)

type Local struct {
	Server string
	Token  string
}

func ReadLocal() (Local, error) {
	dir, err := localconfig.Home()
	if err != nil {
		return Local{}, err
	}
	return ReadLocalAt(dir)
}

func ReadLocalAt(dir string) (Local, error) {
	p := localconfig.Paths{Dir: dir}
	cfg, err := p.Load()
	if err != nil {
		return Local{}, err
	}
	creds, err := p.LoadCredentials()
	if err != nil {
		return Local{}, err
	}
	if cfg.Backend.URL == "" || creds.ClientToken == "" {
		return Local{}, ErrNoLocal
	}
	return Local{Server: cfg.Backend.URL, Token: creds.ClientToken}, nil
}

func (l Local) Loopback() bool {
	u, err := url.Parse(l.Server)
	if err != nil {
		return false
	}
	if u.Hostname() == "localhost" {
		return true
	}
	ip := net.ParseIP(u.Hostname())
	return ip != nil && ip.IsLoopback()
}

func (s *Store) UseLocal(l Local) error {
	if err := s.Save(Profile{Name: LocalName, Server: l.Server}, l.Token); err != nil {
		return err
	}
	return s.Use(LocalName)
}

func (s *Store) AdoptLocal(l Local) (bool, error) {
	if len(s.List()) > 0 || !l.Loopback() {
		return false, nil
	}
	return true, s.UseLocal(l)
}

func (s *Store) SyncLocal(l Local) (bool, error) {
	s.mu.Lock()
	p, ok := s.find(LocalName)
	s.mu.Unlock()
	if !ok || p.Server != l.Server || l.Token == "" {
		return false, nil
	}
	if old, err := s.keychain.Get(LocalName); err == nil && old == l.Token {
		return false, nil
	}
	return true, s.keychain.Set(LocalName, l.Token)
}
