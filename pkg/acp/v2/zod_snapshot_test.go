package acp

import (
	"testing"

	"github.com/austiecodes/solax/pkg/acp/v2/internal/zod/zodsnap"
)

func TestZodSnapshot(t *testing.T) {
	zodsnap.Check(t, zodSchemas, "testdata/zod-snapshot-v2.json.gz")
}
