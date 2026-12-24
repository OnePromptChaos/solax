// Package netproxy validates, redacts, and formats proxy settings for agent
// runtime subprocesses.
package netproxy

import (
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
)

// Direct disables inherited proxy environment variables for a runtime.
const Direct = "direct"

// DefaultNoProxy lists loopback addresses that always bypass a configured proxy.
var DefaultNoProxy = []string{"localhost", "127.0.0.1", "::1"}

var allowedSchemes = []string{"http", "https", "socks5", "socks5h"}

// ErrInvalid indicates a proxy value is not "direct" or a supported proxy URL.
var ErrInvalid = errors.New(`proxy must be "direct" or an http://, https://, socks5://, or socks5h:// URL`)

// Validate checks whether raw is empty, "direct", or a valid proxy URL.
func Validate(raw string) error {
	_, err := Normalize(raw)
	return err
}

// Normalize trims raw, normalizes "direct", and validates and normalizes proxy
// URLs (defaulting bare host:port values to http://). An empty string stays empty.
func Normalize(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", nil
	}
	if strings.EqualFold(s, Direct) {
		return Direct, nil
	}
	u, err := Parse(s)
	if err != nil {
		return "", err
	}
	return u.String(), nil
}

// Parse parses a non-empty proxy URL. Bare host:port values default to http://.
// Errors never include credentials from raw.
func Parse(raw string) (*url.URL, error) {
	s := strings.TrimSpace(raw)
	if s == "" || strings.EqualFold(s, Direct) {
		return nil, ErrInvalid
	}
	if strings.ContainsAny(s, " \t\r\n") {
		return nil, ErrInvalid
	}
	if !strings.Contains(s, "://") {
		s = "http://" + s
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" || u.Hostname() == "" || !slices.Contains(allowedSchemes, strings.ToLower(u.Scheme)) {
		return nil, ErrInvalid
	}
	u.Scheme = strings.ToLower(u.Scheme)
	return u, nil
}

// Redact removes username and password credentials from a proxy value for safe
// display in CLI output, logs, and errors. Malformed non-empty values return "****".
func Redact(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if strings.EqualFold(s, Direct) {
		return Direct
	}
	hasScheme := strings.Contains(s, "://")
	u, err := Parse(s)
	if err != nil {
		return "****"
	}
	if u.User == nil {
		if !hasScheme {
			return strings.TrimPrefix(u.String(), "http://")
		}
		return u.String()
	}
	u.User = nil
	out := u.String()
	scheme, rest, ok := strings.Cut(out, "://")
	if !ok {
		return "****"
	}
	if !hasScheme {
		return "****@" + rest
	}
	return fmt.Sprintf("%s://****@%s", scheme, rest)
}

// IsProxyVar reports whether key is one of the standard proxy environment
// variables (HTTP_PROXY, HTTPS_PROXY, ALL_PROXY, or NO_PROXY), case-insensitively.
func IsProxyVar(key string) bool {
	switch strings.ToUpper(key) {
	case "HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "NO_PROXY":
		return true
	default:
		return false
	}
}

// IsProxyEndpointVar reports whether key sets an upstream proxy endpoint
// (HTTP_PROXY, HTTPS_PROXY, or ALL_PROXY), case-insensitively.
func IsProxyEndpointVar(key string) bool {
	switch strings.ToUpper(key) {
	case "HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY":
		return true
	default:
		return false
	}
}

// BypassHost extracts the hostname from a URL (such as backend.url) so it can
// be added to NO_PROXY. Returns "" when rawURL has no usable host.
func BypassHost(rawURL string) string {
	s := strings.TrimSpace(rawURL)
	if s == "" {
		return ""
	}
	if !strings.Contains(s, "://") {
		s = "http://" + s
	}
	u, err := url.Parse(s)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(u.Hostname())
}

// MergeNoProxy joins comma-separated NO_PROXY lists or single host entries,
// deduplicating case-insensitively while preserving order.
func MergeNoProxy(items ...string) string {
	var out []string
	seen := map[string]bool{}
	for _, item := range items {
		for _, part := range strings.Split(item, ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			key := strings.ToLower(part)
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, part)
		}
	}
	return strings.Join(out, ",")
}
