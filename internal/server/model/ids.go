package model

import (
	"crypto/rand"
	"encoding/hex"
	"strconv"
	"strings"
	"time"
)

const (
	PrefixOwner    = "own"
	PrefixClient   = "cli"
	PrefixMachine  = "mch"
	PrefixAgent    = "agt"
	PrefixMessage  = "msg"
	PrefixSession  = "ses"
	PrefixTask     = "tsk"
	PrefixInput    = "in"
	PrefixWorkflow = "wfl"
	PrefixProject  = "prj"
	PrefixChat     = "cht"
)

const idTimeWidth = 9

func NewID(p string) string { return NewIDAt(p, time.Now()) }

func NewIDAt(p string, ts time.Time) string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	t := strconv.FormatInt(ts.UnixMilli(), 36)
	if n := idTimeWidth - len(t); n > 0 {
		t = strings.Repeat("0", n) + t
	}
	return p + "_" + t + hex.EncodeToString(b[:])
}
