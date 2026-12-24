package netproxy

import (
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
)

const Direct = "direct"

var DefaultNoProxy = []string{"localhost", "127.0.0.1", "::1"}

var allowedSchemes = []string{"http", "https", "socks5", "socks5h"}

var ErrInvalid = errors.New(`proxy must be "direct" or an http://, https://, socks5://, or socks5h:// URL`)

func Validate(raw string) error {
	_, err := Normalize(raw)
	return err
}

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

func IsProxyVar(key string) bool {
	switch strings.ToUpper(key) {
	case "HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "NO_PROXY":
		return true
	default:
		return false
	}
}

func IsProxyEndpointVar(key string) bool {
	switch strings.ToUpper(key) {
	case "HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY":
		return true
	default:
		return false
	}
}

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
