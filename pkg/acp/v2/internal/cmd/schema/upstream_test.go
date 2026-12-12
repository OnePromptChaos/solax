package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestResolve(t *testing.T) {
	dir := t.TempDir()
	const git = `#!/bin/sh
case "$*" in
  *refs/heads/main) echo "1111111111111111111111111111111111111111 refs/heads/main" ;;
  *) cat <<'REFS'
2222222222222222222222222222222222222222 refs/tags/v2.21.0-rc.1
3333333333333333333333333333333333333333 refs/tags/v2.20.0^{}
4444444444444444444444444444444444444444 refs/tags/v2.20.0
5555555555555555555555555555555555555555 refs/tags/v2.9.0
REFS
esac
`
	if err := os.WriteFile(filepath.Join(dir, "git"), []byte(git), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	for ref, digit := range map[string]string{
		"main": "1", "latest": "3", "v2.20.0": "3", "v2.9.0": "5", strings.Repeat("a", 40): "a",
	} {
		got, err := resolve(ref)
		if err != nil || got != strings.Repeat(digit, 40) {
			t.Errorf("resolve(%q) = %q, %v", ref, got, err)
		}
	}
	for _, ref := range []string{"v2.99.0", "v2.21.0-rc.1", "v3.0.0", "abc123", "../main"} {
		if _, err := resolve(ref); err == nil {
			t.Errorf("accepted %q", ref)
		}
	}
}

func TestSyncSDK(t *testing.T) {
	revision := strings.Repeat("a", 40)
	const schema = "src/v2/unstable/schema/"
	for _, failure := range []string{"missing license", "bad schema", "success"} {
		t.Run(failure, func(t *testing.T) {
			mux := http.NewServeMux()
			for remote, local := range map[string]string{
				schema + "types.gen.ts":          "v2/types.gen.ts",
				schema + "zod.gen.ts":            "v2/zod.gen.ts",
				schema + "index.ts":              "v2/index.ts",
				"src/core/schema-deserialize.ts": "schema-deserialize.ts",
				"LICENSE":                        "LICENSE",
			} {
				if failure == "missing license" && local == "LICENSE" {
					continue
				}
				data, err := os.ReadFile(filepath.Join("../../../typescript", local))
				if err != nil {
					t.Fatal(err)
				}
				if failure == "bad schema" && local == "v2/types.gen.ts" {
					data = []byte("export type X = {")
				}
				mux.HandleFunc("/"+revision+"/"+remote, func(w http.ResponseWriter, r *http.Request) {
					w.Write(data)
				})
			}
			server := httptest.NewServer(mux)
			defer server.Close()
			dir := t.TempDir()
			files := []result{
				{filepath.Join(dir, "typescript/REVISION"), []byte("old")},
				{filepath.Join(dir, "typescript/v2/index.ts"), []byte("old")},
				{filepath.Join(dir, "types.gen.go"), []byte("old")},
			}
			if err := write(files); err != nil {
				t.Fatal(err)
			}
			if err := syncSDK(server.URL, revision, dir, true); err == nil {
				t.Fatal("check accepted stale files")
			}
			if failure != "success" {
				if err := syncSDK(server.URL, revision, dir, false); err == nil {
					t.Fatal("updated from an incomplete or invalid SDK")
				}
			}
			for _, file := range files {
				if got, err := os.ReadFile(file.path); err != nil || !bytes.Equal(got, file.data) {
					t.Fatalf("changed %s before a successful update", file.path)
				}
			}
			if failure == "success" {
				if err := syncSDK(server.URL, revision, dir, false); err != nil {
					t.Fatal(err)
				}
				if err := syncSDK(server.URL, revision, dir, true); err != nil {
					t.Fatal(err)
				}
				if got, err := os.ReadFile(files[0].path); err != nil || string(got) != revision+"\n" {
					t.Fatalf("revision = %q, %v", got, err)
				}
			}
		})
	}
}
