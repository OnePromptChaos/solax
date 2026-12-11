package agent

import (
	"math/rand/v2"
	"strconv"
)

func NewRun() string { return strconv.FormatUint(uint64(rand.Uint32()), 36) }

func RunScoped(run, id string) string {
	if run == "" {
		return id
	}
	return run + ":" + id
}
