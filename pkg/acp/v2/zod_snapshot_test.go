package acp

import (
	"testing"

	"github.com/austiecodes/solax/pkg/acp/v2/internal/zod/zodsnap"
)

// TestZodSnapshot pins the evaluator's results on a corpus derived from every
// rule; rewrite it with -update-zod-snapshot only for an intended change.
func TestZodSnapshot(t *testing.T) {
	zodsnap.Check(t, zodSchemas, "testdata/zod-snapshot-v2.json.gz")
}
