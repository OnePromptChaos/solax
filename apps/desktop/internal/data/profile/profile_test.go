package profile

import (
	"os"
	"path/filepath"
	"testing"
)

type mem map[string]string

func (m mem) Get(p string) (string, error) { return m[p], nil }
func (m mem) Set(p, t string) error        { m[p] = t; return nil }
func (m mem) Delete(p string) error        { delete(m, p); return nil }

func TestStoreRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "profiles.json")
	sec := mem{}
	s, err := Open(path, sec)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Current(); err != ErrNoProfile {
		t.Fatalf("empty store Current = %v", err)
	}
	if err := s.Save(Profile{Name: "local", Server: "http://x/"}, "sxc_1"); err != nil {
		t.Fatal(err)
	}
	s2, err := Open(path, sec)
	if err != nil {
		t.Fatal(err)
	}
	p, tok, err := s2.Current()
	if err != nil || p.Server != "http://x" || tok != "sxc_1" {
		t.Fatalf("current = %+v %q %v", p, tok, err)
	}
	if err := s2.Save(Profile{Name: "local", Server: "http://y"}, ""); err != nil {
		t.Fatal(err)
	}
	if _, tok, _ := s2.Current(); tok != "sxc_1" {
		t.Fatalf("token = %q", tok)
	}
	if err := s2.Remove("local"); err != nil || len(s2.List()) != 0 || sec["local"] != "" {
		t.Fatalf("remove: %v %+v %v", err, s2.List(), sec)
	}
}

func TestActive(t *testing.T) {
	path := filepath.Join(t.TempDir(), "profiles.json")
	s, err := Open(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if p, ok := s.Active(); ok {
		t.Fatalf("empty store: Active = %+v, true", p)
	}
	if err := s.Save(Profile{Name: "work", Server: "https://solax.example.com/"}, ""); err != nil {
		t.Fatal(err)
	}
	if err := s.Save(Profile{Name: "home", Server: "http://127.0.0.1:8740"}, ""); err != nil {
		t.Fatal(err)
	}
	want := Profile{Name: "work", Server: "https://solax.example.com"}
	if p, ok := s.Active(); !ok || p != want {
		t.Fatalf("Active = %+v, %t; want %+v", p, ok, want)
	}
	if err := s.Use("home"); err != nil {
		t.Fatal(err)
	}
	s2, err := Open(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	want = Profile{Name: "home", Server: "http://127.0.0.1:8740"}
	if p, ok := s2.Active(); !ok || p != want {
		t.Fatalf("reopened: Active = %+v, %t; want %+v", p, ok, want)
	}
}

func TestActiveMissing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "profiles.json")
	b := `{"current": "gone", "profiles": [{"name": "work", "server": "https://solax.example.com"}]}`
	if err := os.WriteFile(path, []byte(b), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := Open(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if p, ok := s.Active(); ok {
		t.Fatalf("Active = %+v, true; want false", p)
	}
}
