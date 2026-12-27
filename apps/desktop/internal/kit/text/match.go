package text

import (
	"strings"
	"unicode"
)

func BacktickFence(str string) string {
	longest, run := 0, 0
	for i := 0; i < len(str); i++ {
		if str[i] == '`' {
			run++
			longest = max(longest, run)
		} else {
			run = 0
		}
	}
	return strings.Repeat("`", max(3, longest+1))
}

func FuzzyScore(query, str string) int {
	if query == "" {
		return 0
	}
	return fuzzySubsequence(strings.ToLower(query), strings.ToLower(str))
}

func FuzzyScoreSubstring(query, str string) int {
	if query == "" {
		return 0
	}
	ql := strings.ToLower(query)
	tl := strings.ToLower(str)
	if idx := strings.Index(tl, ql); idx >= 0 {
		bonus := 200
		if idx == 0 {
			bonus += 40
		}
		return bonus - idx - len(tl)
	}
	return fuzzySubsequence(ql, tl)
}

func fuzzySubsequence(ql, tl string) int {
	q := []rune(ql)
	r := []rune(tl)
	score, qi, run := 0, 0, 0
	for i := 0; i < len(r) && qi < len(q); i++ {
		if q[qi] == ' ' {
			qi++
			continue
		}
		if r[i] == q[qi] {
			bonus := 1
			if i == 0 || !unicode.IsLetter(r[i-1]) && !unicode.IsDigit(r[i-1]) {
				bonus += 6
			}
			run++
			score += bonus + run*2
			qi++
		} else {
			run = 0
		}
	}
	for qi < len(q) && q[qi] == ' ' {
		qi++
	}
	if qi < len(q) {
		return -1
	}
	return score*10 - len(r)
}
