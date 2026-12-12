package main

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const sdkURL = "https://raw.githubusercontent.com/agentclientprotocol/typescript-sdk"

var commitSHA = regexp.MustCompile(`^[0-9a-f]{40}$`)

func resolve(ref string) (string, error) {
	if commitSHA.MatchString(ref) {
		return ref, nil
	}
	cmd := exec.Command("bash", "../../../tools/latest.sh", ref)
	cmd.Stderr = os.Stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("resolve TypeScript SDK %q: %w", ref, err)
	}
	revision := strings.TrimSpace(string(out))
	if !commitSHA.MatchString(revision) {
		return "", fmt.Errorf("invalid TypeScript SDK commit %q", revision)
	}
	return revision, nil
}

func syncSDK(baseURL, revision, output string, check bool) error {
	dir, err := os.MkdirTemp("", "solax-acp-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	const schema = "src/v2/unstable/schema/"
	files := []struct{ remote, local string }{
		{schema + "types.gen.ts", "v2/types.gen.ts"},
		{schema + "index.ts", "v2/index.ts"},
		{schema + "zod.gen.ts", "v2/zod.gen.ts"},
		{"src/core/schema-deserialize.ts", "schema-deserialize.ts"},
		{"LICENSE", "LICENSE"},
	}
	if err := os.MkdirAll(filepath.Join(dir, "v2"), 0755); err != nil {
		return err
	}
	client := &http.Client{Timeout: 30 * time.Second}
	var snapshot []result
	for _, file := range files {
		url := baseURL + "/" + revision + "/" + file.remote
		data, err := download(client, url)
		if err != nil {
			return fmt.Errorf("fetch %s: %w", url, err)
		}
		if err := os.WriteFile(filepath.Join(dir, file.local), data, 0644); err != nil {
			return err
		}
		snapshot = append(snapshot, result{file.local, data})
	}
	snapshot = append(snapshot, result{"REVISION", []byte(revision + "\n")})
	return generate(filepath.Join(dir, "v2"), output, snapshot, check)
}

func download(client *http.Client, url string) ([]byte, error) {
	resp, err := client.Get(url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %s", resp.Status)
	}
	const maxSize = 8 << 20
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxSize+1))
	if err != nil {
		return nil, err
	}
	if len(data) == 0 || len(data) > maxSize {
		return nil, fmt.Errorf("expected 1 to %d bytes, received %d", maxSize, len(data))
	}
	return data, nil
}
