package model

import (
	"time"

	"github.com/austiecodes/solax/pkg/protocol"
)

func (m Machine) HasRuntime(k protocol.Kind) bool {
	for _, d := range m.Runtimes {
		if d.Kind == k && d.OK {
			return true
		}
	}
	return false
}

func (m Machine) Reports(k protocol.Kind) bool {
	for _, d := range m.Runtimes {
		if d.Kind == k {
			return true
		}
	}
	return false
}

const PairTTL = 24 * time.Hour
