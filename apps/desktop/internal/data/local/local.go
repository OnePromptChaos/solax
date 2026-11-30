package local

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"
)

const saveDelay = 250 * time.Millisecond

type file struct {
	Global   map[string]json.RawMessage `json:"global,omitempty"`
	Profiles map[string]entry           `json:"profiles,omitempty"`
}

type entry struct {
	Server   string                     `json:"server"`
	Sections map[string]json.RawMessage `json:"sections,omitempty"`
}

type Store struct {
	path string
	post func(func())

	data   file
	name   string
	server string

	dirty bool
	timer *time.Timer
	seq   uint64
	last  []byte
	saves sync.WaitGroup

	mu      sync.Mutex
	written uint64
}

func New(path string, post func(func())) *Store {
	s := &Store{path: path, post: post}
	if path != "" {
		s.data = load(path)
	}
	if s.data.Global == nil {
		s.data.Global = map[string]json.RawMessage{}
	}
	if s.data.Profiles == nil {
		s.data.Profiles = map[string]entry{}
	}
	return s
}

func load(path string) file {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return file{}
	}
	if err != nil {
		log.Printf("solax: read %s: %v", path, err)
		return file{}
	}
	var f file
	if err := json.Unmarshal(b, &f); err != nil {
		log.Printf("solax: read %s: %v", path, err)
		return file{}
	}
	delete(f.Profiles, "")
	compact(f.Global)
	for _, e := range f.Profiles {
		compact(e.Sections)
	}
	return f
}

func compact(m map[string]json.RawMessage) {
	for k, raw := range m {
		var b bytes.Buffer
		if json.Compact(&b, raw) == nil {
			m[k] = b.Bytes()
		}
	}
}

func (s *Store) Read(section string, v any) bool {
	return decode(s.data.Global[section], v)
}

func (s *Store) Write(section string, v any) {
	if put(s.data.Global, section, v) {
		s.changed()
	}
}

func (s *Store) ReadProfile(section string, v any) bool {
	if s.name == "" {
		return false
	}
	return decode(s.data.Profiles[s.name].Sections[section], v)
}

func (s *Store) WriteProfile(section string, v any) {
	if s.name == "" {
		return
	}
	e, ok := s.data.Profiles[s.name]
	if !ok {
		e.Server = s.server
	}
	if e.Sections == nil {
		e.Sections = map[string]json.RawMessage{}
	}
	if put(e.Sections, section, v) {
		s.data.Profiles[s.name] = e
		s.changed()
	}
}

func (s *Store) Profile() (name, server string) {
	return s.name, s.server
}

func (s *Store) SetProfile(name, server string) {
	s.name, s.server = name, server
	if name == "" {
		return
	}
	if e, ok := s.data.Profiles[name]; ok && e.Server == server {
		return
	}
	s.data.Profiles[name] = entry{Server: server}
	s.changed()
}

func (s *Store) DeleteProfile(name string) {
	if _, ok := s.data.Profiles[name]; ok {
		delete(s.data.Profiles, name)
		s.changed()
	}
}

func (s *Store) KeepProfiles(names []string) {
	for name := range s.data.Profiles {
		if !slices.Contains(names, name) {
			s.DeleteProfile(name)
		}
	}
}

func (s *Store) Flush() error {
	if s.path == "" {
		return nil
	}
	if s.timer != nil {
		s.timer.Stop()
	}
	if s.dirty {
		s.encode()
	}
	s.saves.Wait()
	if s.last == nil {
		return nil
	}
	return s.write(s.seq, s.last)
}

func (s *Store) changed() {
	if s.path == "" {
		return
	}
	s.dirty = true
	if s.timer == nil {
		s.timer = time.AfterFunc(saveDelay, s.fire)
		return
	}
	s.timer.Reset(saveDelay)
}

func (s *Store) fire() {
	s.post(s.save)
}

func (s *Store) save() {
	if !s.dirty || !s.encode() {
		return
	}
	seq, b := s.seq, s.last
	s.saves.Go(func() {
		if err := s.write(seq, b); err != nil {
			log.Printf("solax: save %s: %v", s.path, err)
		}
	})
}

func (s *Store) encode() bool {
	b, err := json.MarshalIndent(s.data, "", "  ")
	if err != nil {
		log.Printf("solax: encode %s: %v", s.path, err)
		return false
	}
	s.dirty = false
	s.seq++
	s.last = b
	return true
}

func (s *Store) write(seq uint64, b []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if seq <= s.written {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, s.path); err != nil {
		return err
	}
	s.written = seq
	return nil
}

func decode(raw json.RawMessage, v any) bool {
	return raw != nil && json.Unmarshal(raw, v) == nil
}

func put(m map[string]json.RawMessage, section string, v any) bool {
	b, err := json.Marshal(v)
	if err != nil {
		log.Printf("solax: encode section %q: %v", section, err)
		return false
	}
	if bytes.Equal(m[section], b) {
		return false
	}
	m[section] = b
	return true
}
