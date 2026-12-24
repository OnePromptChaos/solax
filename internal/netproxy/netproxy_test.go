package netproxy

import (
	"strings"
	"testing"
)

func TestNormalizeAndValidate(t *testing.T) {
	valid := map[string]string{
		"":                                       "",
		"   ":                                    "",
		"direct":                                 "direct",
		"DIRECT":                                 "direct",
		"127.0.0.1:7890":                         "http://127.0.0.1:7890",
		"http://127.0.0.1:7890":                  "http://127.0.0.1:7890",
		"HTTPS://proxy.example.com:8443":         "https://proxy.example.com:8443",
		"socks5://user:pass@10.12.200.130:8504":  "socks5://user:pass@10.12.200.130:8504",
		"socks5h://user:pass@10.12.200.130:8504": "socks5h://user:pass@10.12.200.130:8504",
		"socks5://[::1]:1080":                    "socks5://[::1]:1080",
	}
	for in, want := range valid {
		got, err := Normalize(in)
		if err != nil {
			t.Errorf("Normalize(%q) unexpected error: %v", in, err)
			continue
		}
		if got != want {
			t.Errorf("Normalize(%q) = %q, want %q", in, got, want)
		}
		if err := Validate(in); err != nil {
			t.Errorf("Validate(%q) unexpected error: %v", in, err)
		}
	}

	invalid := []string{
		"ftp://127.0.0.1:21",
		"socks4://127.0.0.1:1080",
		"http://",
		"://broken",
		"http://user:secret@bad host:8080",
		"socks5://:1080",
	}
	for _, in := range invalid {
		_, err := Normalize(in)
		if err == nil {
			t.Errorf("Normalize(%q) = nil error, want error", in)
			continue
		}
		if strings.Contains(err.Error(), "secret") {
			t.Errorf("Normalize(%q) error leaked credentials: %v", in, err)
		}
	}
}

func TestRedact(t *testing.T) {
	cases := map[string]string{
		"":                                      "",
		"direct":                                "direct",
		"DIRECT":                                "direct",
		"http://127.0.0.1:7890":                 "http://127.0.0.1:7890",
		"127.0.0.1:7890":                        "127.0.0.1:7890",
		"socks5://user:pass@10.12.200.130:8504": "socks5://****@10.12.200.130:8504",
		"socks5://user@10.12.200.130:8504":      "socks5://****@10.12.200.130:8504",
		"user:pass@10.12.200.130:8504":          "****@10.12.200.130:8504",
		"socks5://[::1]:1080":                   "socks5://[::1]:1080",
		"ftp://user:pass@bad":                   "****",
		"://bad":                                "****",
	}
	for in, want := range cases {
		if got := Redact(in); got != want {
			t.Errorf("Redact(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestBypassHost(t *testing.T) {
	cases := map[string]string{
		"":                             "",
		"http://127.0.0.1:8740":        "127.0.0.1",
		"https://solax.internal:8443":  "solax.internal",
		"http://10.0.1.5:8740/api/v1":  "10.0.1.5",
		"http://[::1]:8740":            "::1",
		"10.0.1.5:8740":                "10.0.1.5",
		"://bad":                       "",
	}
	for in, want := range cases {
		if got := BypassHost(in); got != want {
			t.Errorf("BypassHost(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestMergeNoProxy(t *testing.T) {
	got := MergeNoProxy("localhost, 127.0.0.1, ::1", "10.0.1.5", "LOCALHOST,10.0.0.0/8, 10.0.1.5 , .corp.local")
	want := "localhost,127.0.0.1,::1,10.0.1.5,10.0.0.0/8,.corp.local"
	if got != want {
		t.Fatalf("MergeNoProxy = %q, want %q", got, want)
	}
}
