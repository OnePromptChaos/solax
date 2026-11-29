package locale

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
)

const (
	English = "en"
	Chinese = "zh-Hans"
)

const EnvLang = "SOLAX_LANG"

var current atomic.Pointer[string]

func Lang() string {
	if l := current.Load(); l != nil {
		return *l
	}
	return English
}

func Set(lang string) {
	if lang != Chinese {
		lang = English
	}
	current.Store(&lang)
}

func Match(tag string) string {
	t := strings.ToLower(strings.TrimSpace(tag))
	t, _, _ = strings.Cut(t, ".")
	t, _, _ = strings.Cut(t, "@")
	t = strings.ReplaceAll(t, "_", "-")
	switch {
	case t == "" || t == "auto" || t == "system":
		return ""
	case t == "zh" || strings.HasPrefix(t, "zh-"):
		return Chinese
	}
	return English
}

func Valid(tag string) bool {
	t := Match(tag)
	if t != English {
		return true
	}
	l := strings.ToLower(strings.TrimSpace(tag))
	return l == "en" || strings.HasPrefix(l, "en-") || strings.HasPrefix(l, "en_")
}

func Detect(configured string) string {
	for _, v := range []string{os.Getenv(EnvLang), configured} {
		if l := Match(v); l != "" {
			return l
		}
	}
	for _, k := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		if v := os.Getenv(k); v != "" {
			if l := Match(v); l != "" {
				return l
			}
			return English
		}
	}
	return English
}

func T(msg string) string {
	if Lang() == Chinese {
		if s, ok := zhHans[msg]; ok {
			return s
		}
	}
	return msg
}

func Has(msg string) bool {
	_, ok := zhHans[msg]
	return ok
}

func Tf(format string, args ...any) string {
	return fmt.Sprintf(T(format), args...)
}

func Bool(b bool) string { return T(strconv.FormatBool(b)) }
