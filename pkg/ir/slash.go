package ir

import (
	"slices"
	"strings"
)

func ParseSlash(text string) (name, args string, ok bool) {
	s := strings.TrimSpace(text)
	if !strings.HasPrefix(s, "/") {
		return "", "", false
	}
	s = s[1:]
	if s == "" {
		return "", "", false
	}
	if i := strings.IndexAny(s, " \t\r\n"); i >= 0 {
		name, args = s[:i], strings.TrimSpace(s[i+1:])
	} else {
		name = s
	}
	if !validCommandName(name) {
		return "", "", false
	}
	return name, args, true
}

func FormatSlash(name, args string) string {
	name = strings.TrimPrefix(strings.TrimSpace(name), "/")
	args = strings.TrimSpace(args)
	if args == "" {
		return "/" + name
	}
	return "/" + name + " " + args
}

func validCommandName(s string) bool {
	if s == "" {
		return false
	}
	for i, r := range s {
		ok := (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_'
		if i > 0 {
			ok = ok || r == '-' || r == ':' || r == '.'
		}
		if !ok {
			return false
		}
	}
	return true
}

func FilterCommands(cmds []Command, scope CommandScope) []Command {
	if len(cmds) == 0 {
		return nil
	}
	var out []Command
	for _, c := range cmds {
		if c.Allowed(scope) {
			out = append(out, c)
		}
	}
	return out
}

func MatchCommand(cmds []Command, name string) (Command, bool) {
	for _, c := range cmds {
		if strings.EqualFold(c.Name, name) {
			return c, true
		}
	}
	for _, c := range cmds {
		if slices.ContainsFunc(c.Aliases, func(a string) bool { return strings.EqualFold(a, name) }) {
			return c, true
		}
	}
	return Command{}, false
}

func ResolveCommand(cmds []Command, text string) (Command, string, bool) {
	name, args, ok := ParseSlash(text)
	if !ok {
		return Command{}, "", false
	}
	c, ok := MatchCommand(cmds, name)
	if !ok {
		return Command{}, "", false
	}
	return c, args, true
}

func FindCommand(cmds []Command, text string) (Command, bool) {
	c, _, ok := ResolveCommand(cmds, text)
	return c, ok
}

func SuperOnly(cmds []Command, text string) (Command, bool) {
	c, ok := FindCommand(cmds, text)
	return c, ok && c.Scope == CommandScopeSuper
}

func UnsupportedCommand(cmds []Command, text string) (Command, bool) {
	c, ok := FindCommand(cmds, text)
	return c, ok && !c.Supported()
}

func SlashPrefix(draft string) (query string, ok bool) {
	s := strings.TrimLeft(draft, " \t")
	if !strings.HasPrefix(s, "/") {
		return "", false
	}
	rest := s[1:]
	if strings.ContainsAny(rest, " \t\r\n") {
		return "", false
	}
	if rest != "" && !validCommandName(rest) {
		return "", false
	}
	return strings.ToLower(rest), true
}

func SuggestCommands(cmds []Command, scope CommandScope, draft string) []Command {
	q, ok := SlashPrefix(draft)
	if !ok {
		return nil
	}
	type ranked struct {
		cmd  Command
		rank int
	}
	var hits []ranked
	for _, c := range cmds {
		if !c.Allowed(scope) {
			continue
		}
		r := matchRank(c, q)
		if r < 0 {
			continue
		}
		if !c.Supported() {
			r += 10
		}
		hits = append(hits, ranked{cmd: c, rank: r})
	}
	slices.SortStableFunc(hits, func(a, b ranked) int { return a.rank - b.rank })
	if len(hits) == 0 {
		return nil
	}
	out := make([]Command, len(hits))
	for i, h := range hits {
		out[i] = h.cmd
	}
	return out
}

func matchRank(c Command, q string) int {
	if q == "" {
		return 0
	}
	name := strings.ToLower(c.Name)
	if name == q {
		return 0
	}
	for _, a := range c.Aliases {
		if strings.ToLower(a) == q {
			return 0
		}
	}
	if strings.HasPrefix(name, q) {
		return 1
	}
	for _, a := range c.Aliases {
		if strings.HasPrefix(strings.ToLower(a), q) {
			return 2
		}
	}
	if strings.Contains(name, q) {
		return 3
	}
	return -1
}

func MergeCommands(groups ...[]Command) []Command {
	var out []Command
	names := map[string]int{}
	for _, g := range groups {
		for _, c := range g {
			key := commandKey(c.Name)
			if key == "" {
				continue
			}
			if i, ok := names[key]; ok {
				out[i] = enrichCommand(out[i], c)
				continue
			}
			names[key] = len(out)
			out = append(out, c)
		}
	}
	taken := map[string]bool{}
	for i := range out {
		aliases := slices.DeleteFunc(slices.Clone(out[i].Aliases), func(a string) bool {
			key := commandKey(a)
			if _, isName := names[key]; key == "" || isName || taken[key] {
				return true
			}
			taken[key] = true
			return false
		})
		if len(aliases) == 0 {
			aliases = nil
		}
		out[i].Aliases = aliases
	}
	return out
}

func commandKey(name string) string {
	return strings.ToLower(strings.TrimSpace(name))
}

func enrichCommand(dst, src Command) Command {
	if dst.Description == "" {
		dst.Description = src.Description
	}
	if dst.ArgsHint == "" {
		dst.ArgsHint = src.ArgsHint
	}
	if len(dst.Aliases) == 0 && len(src.Aliases) > 0 {
		dst.Aliases = slices.Clone(src.Aliases)
	}
	if dst.Source == "" {
		dst.Source = src.Source
	}
	if dst.Scope == "" {
		dst.Scope = src.Scope
	}
	dst.Resets = dst.Resets || src.Resets
	if dst.Unsupported == "" {
		dst.Unsupported = src.Unsupported
	}
	return dst
}
