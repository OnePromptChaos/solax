package model

import "github.com/austiecodes/solax/pkg/protocol"

func (j Task) Code() string { return protocol.TaskCode(j.Number, j.ID) }
