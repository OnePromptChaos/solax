package supervisor

import (
	"errors"
	"testing"

	"github.com/austiecodes/solax/internal/acprpc"
	"github.com/austiecodes/solax/internal/daemon/workspace"
	"github.com/austiecodes/solax/internal/errs"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
)

func TestReadFileError(t *testing.T) {
	for _, tt := range []struct {
		name string
		err  error
		code acp.ErrorCode
	}{
		{name: "invalid", err: errs.ErrInvalid, code: acp.ErrorCodeInvalidParams},
		{name: "missing", err: errs.ErrNotFound, code: acp.ErrorCodeResourceNotFound},
		{name: "permission", err: workspace.ErrFilePermission, code: acprpc.ReadFilePermissionDenied},
		{name: "directory", err: workspace.ErrFileDirectory, code: acprpc.ReadFileDirectory},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := readFileError(tt.err)
			if got.Code != tt.code {
				t.Fatalf("code = %v, want %v", got.Code, tt.code)
			}
		})
	}
	if got := readFileError(errors.New("disk failure")); got.Code != acp.ErrorCodeInternalError {
		t.Fatalf("unknown code = %v", got.Code)
	}
}
