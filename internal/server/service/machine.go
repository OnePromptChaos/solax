package service

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/austiecodes/solax/internal/errs"
	"github.com/austiecodes/solax/internal/server/model"
	"github.com/austiecodes/solax/pkg/protocol"
)

func RegisterMachine(ctx context.Context, a model.Actor, name, tokenHash string) (model.Machine, error) {
	if err := requireHuman(a); err != nil {
		return model.Machine{}, err
	}
	if err := validMachine(name, tokenHash); err != nil {
		return model.Machine{}, err
	}
	var m model.Machine
	err := model.Atomic(ctx, func(tx *model.Queries) error {
		existing, err := tx.GetMachineByTokenHash(ctx, tokenHash)
		switch {
		case err == nil:
			if existing.OwnerID != a.OwnerID || existing.State == model.MachineRevoked {
				return fmt.Errorf("%w: token already used", errs.ErrConflict)
			}
			existing.State, existing.PairCode, existing.PairUntil = model.MachineApproved, "", time.Time{}
			existing.Name = name
			m = existing
		case errors.Is(err, sql.ErrNoRows):
			m = model.Machine{ID: model.NewIDAt(model.PrefixMachine, clock()), OwnerID: a.OwnerID, Name: name,
				State: model.MachineApproved, TokenHash: tokenHash}
		default:
			return err
		}
		return tx.SaveMachine(ctx, model.SaveMachineParams(m))
	})
	return m, err
}

func EnrollMachine(ctx context.Context, name, tokenHash string) (model.Machine, error) {
	if err := validMachine(name, tokenHash); err != nil {
		return model.Machine{}, err
	}
	var m model.Machine
	err := model.Atomic(ctx, func(tx *model.Queries) error {
		owners, err := tx.ListOwners(ctx)
		if err != nil {
			return err
		}
		if len(owners) == 0 {
			return fmt.Errorf("%w: server not initialised", errs.ErrUnavailable)
		}
		existing, err := tx.GetMachineByTokenHash(ctx, tokenHash)
		switch {
		case err == nil:
			if existing.State != model.MachinePending {
				m = existing
				return nil
			}
			if clock().Before(existing.PairUntil) {
				m = existing
				return nil
			}
			existing.PairCode, existing.PairUntil = newPairCode(), clock().Add(model.PairTTL)
			m = existing
		case errors.Is(err, sql.ErrNoRows):
			m = model.Machine{ID: model.NewIDAt(model.PrefixMachine, clock()), OwnerID: owners[0].ID, Name: name,
				State: model.MachinePending, TokenHash: tokenHash, PairCode: newPairCode(), PairUntil: clock().Add(model.PairTTL)}
		default:
			return err
		}
		return tx.SaveMachine(ctx, model.SaveMachineParams(m))
	})
	return m, err
}

func ApproveMachine(ctx context.Context, a model.Actor, code string) (model.Machine, error) {
	if err := requireHuman(a); err != nil {
		return model.Machine{}, err
	}
	code = normPairCode(code)
	if code == "" {
		return model.Machine{}, fmt.Errorf("%w: empty pairing code", errs.ErrInvalid)
	}
	var m model.Machine
	err := model.Atomic(ctx, func(tx *model.Queries) error {
		var err error
		m, err = tx.GetMachineByPairCode(ctx, code)
		if err != nil {
			return err
		}
		if err := owned(a, m.OwnerID); err != nil {
			return err
		}
		if m.State != model.MachinePending || !clock().Before(m.PairUntil) {
			return fmt.Errorf("%w: pairing code expired", errs.ErrNotFound)
		}
		m.State, m.PairCode, m.PairUntil = model.MachineApproved, "", time.Time{}
		return tx.SaveMachine(ctx, model.SaveMachineParams(m))
	})
	return m, err
}

func RevokeMachine(ctx context.Context, a model.Actor, machineID string) error {
	if err := requireHuman(a); err != nil {
		return err
	}
	err := model.Atomic(ctx, func(tx *model.Queries) error {
		m, err := tx.GetMachine(ctx, machineID)
		if err != nil {
			return err
		}
		if err := owned(a, m.OwnerID); err != nil {
			return err
		}
		m.State, m.Online, m.PairCode, m.PairUntil = model.MachineRevoked, false, "", time.Time{}
		return tx.SaveMachine(ctx, model.SaveMachineParams(m))
	})
	if err != nil {
		return err
	}
	Disconnect(machineID)
	return nil
}

func validMachine(name, tokenHash string) error {
	if strings.TrimSpace(name) == "" || len(name) > 64 {
		return fmt.Errorf("%w: machine name must be 1-64 characters", errs.ErrInvalid)
	}
	if len(tokenHash) != 64 {
		return fmt.Errorf("%w: token_hash must be a hex SHA-256", errs.ErrInvalid)
	}
	return nil
}

const pairAlphabet = "ABCDEFGHJKMNPQRSTUVWXYZ23456789"

func newPairCode() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	out := make([]byte, 0, 9)
	for i, v := range b {
		if i == 4 {
			out = append(out, '-')
		}
		out = append(out, pairAlphabet[int(v)%len(pairAlphabet)])
	}
	return string(out)
}

func normPairCode(code string) string {
	c := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(code), "-", ""))
	if len(c) != 8 {
		return ""
	}
	return c[:4] + "-" + c[4:]
}

func MachineConnected(ctx context.Context, machineID string, h protocol.MachineInfo) error {
	var owner string
	err := model.Atomic(ctx, func(tx *model.Queries) error {
		m, err := tx.GetMachine(ctx, machineID)
		if err != nil {
			return err
		}
		if m.State != model.MachineApproved {
			return errs.ErrForbidden
		}
		m.Online, m.LastSeen, m.Runtimes = true, clock(), h.Runtimes
		owner = m.OwnerID
		if err := tx.SaveMachine(ctx, model.SaveMachineParams(m)); err != nil {
			return err
		}
		sessions, err := tx.ListSessionsOnMachine(ctx, machineID)
		if err != nil {
			return err
		}
		for _, ses := range sessions {
			state, live := h.Sessions[ses.ID]
			if live == ses.Live && (!live || state == ses.State) {
				continue
			}
			ses.Live, ses.UpdatedAt = live, clock()
			if live {
				ses.State = state
			} else {
				ses.State = model.SessionStopped
				ses.TokenEpoch++
			}
			if err := tx.SaveSession(ctx, model.SaveSessionParams(ses)); err != nil {
				return err
			}
		}
		return nil
	})
	if err == nil {
		Publish(ctx, owner, PushMachines, nil)
		Wake()
	}
	return err
}

func MachineDisconnected(ctx context.Context, machineID string) error {
	var owner string
	err := model.Atomic(ctx, func(tx *model.Queries) error {
		m, err := tx.GetMachine(ctx, machineID)
		if err != nil {
			return err
		}
		owner = m.OwnerID
		m.Online, m.LastSeen = false, clock()
		return tx.SaveMachine(ctx, model.SaveMachineParams(m))
	})
	if err == nil {
		Publish(ctx, owner, PushMachines, nil)
	}
	return err
}

func Heartbeat(ctx context.Context, machineID string) error {
	return model.Write.TouchMachine(ctx, clock(), machineID)
}

func RuntimesChanged(ctx context.Context, machineID string, runtimes []protocol.RuntimeProbe) error {
	owner, err := model.Write.UpdateRuntimes(ctx, model.Runtimes(runtimes), machineID)
	if err != nil {
		return model.DBError(err)
	}
	Publish(ctx, owner, PushMachines, nil)
	Wake()
	return nil
}

func Machines(ctx context.Context, a model.Actor) ([]model.Machine, error) {
	if err := requireManager(a); err != nil {
		return nil, err
	}
	return model.Read.ListMachines(ctx, a.OwnerID)
}

var ListDirectories = func(ctx context.Context, machineID string, req protocol.DirectoryRequest) (protocol.DirectoryList, error) {
	return protocol.DirectoryList{}, errs.ErrUnavailable
}

var ReadFile = func(ctx context.Context, machineID string, req protocol.FileReadRequest) (protocol.FileReadResult, error) {
	return protocol.FileReadResult{}, errs.ErrUnavailable
}

var GitStatus = func(ctx context.Context, machineID string, req protocol.GitStatusRequest) (protocol.GitStatusResult, error) {
	return protocol.GitStatusResult{}, errs.ErrUnavailable
}

var GitDiff = func(ctx context.Context, machineID string, req protocol.GitDiffRequest) (protocol.GitDiffResult, error) {
	return protocol.GitDiffResult{}, errs.ErrUnavailable
}

var LSPDefinition = func(ctx context.Context, machineID string, req protocol.LSPPositionRequest) (protocol.LSPLocationsResult, error) {
	return protocol.LSPLocationsResult{}, errs.ErrUnavailable
}

var LSPReferences = func(ctx context.Context, machineID string, req protocol.LSPPositionRequest) (protocol.LSPLocationsResult, error) {
	return protocol.LSPLocationsResult{}, errs.ErrUnavailable
}

var LSPImplementation = func(ctx context.Context, machineID string, req protocol.LSPPositionRequest) (protocol.LSPLocationsResult, error) {
	return protocol.LSPLocationsResult{}, errs.ErrUnavailable
}

var LSPHover = func(ctx context.Context, machineID string, req protocol.LSPPositionRequest) (protocol.LSPHoverResult, error) {
	return protocol.LSPHoverResult{}, errs.ErrUnavailable
}

var LSPSymbols = func(ctx context.Context, machineID string, req protocol.LSPDocumentRequest) (protocol.LSPSymbolsResult, error) {
	return protocol.LSPSymbolsResult{}, errs.ErrUnavailable
}

var LSPDiagnostics = func(ctx context.Context, machineID string, req protocol.LSPDocumentRequest) (protocol.LSPDiagnosticsResult, error) {
	return protocol.LSPDiagnosticsResult{}, errs.ErrUnavailable
}

func MachineDirectories(ctx context.Context, a model.Actor, machineID string, req protocol.DirectoryRequest) (protocol.DirectoryList, error) {
	var empty protocol.DirectoryList
	if err := requireHuman(a); err != nil {
		return empty, err
	}
	m, err := model.Read.GetMachine(ctx, machineID)
	if err != nil {
		return empty, err
	}
	if err := owned(a, m.OwnerID); err != nil {
		return empty, err
	}
	if m.State != model.MachineApproved {
		return empty, errs.ErrForbidden
	}
	if len(req.Path) > 4096 || len(req.Filter) > 1024 || strings.Contains(req.Filter, "/") || req.Limit < 0 || req.Offset < 0 {
		return empty, errs.ErrInvalid
	}
	req.Path, err = folderPath(req.Path)
	if err != nil {
		return empty, err
	}
	if !m.Online {
		return empty, errs.ErrUnavailable
	}
	return ListDirectories(ctx, m.ID, req)
}

func MachineFile(ctx context.Context, a model.Actor, machineID string, req protocol.FileReadRequest) (protocol.FileReadResult, error) {
	var empty protocol.FileReadResult
	if err := requireHuman(a); err != nil {
		return empty, err
	}
	m, err := model.Read.GetMachine(ctx, machineID)
	if err != nil {
		return empty, err
	}
	if err := owned(a, m.OwnerID); err != nil {
		return empty, err
	}
	if m.State != model.MachineApproved {
		return empty, errs.ErrForbidden
	}
	if len(req.Path) > 4096 || req.Offset < 0 || req.Length < 0 {
		return empty, errs.ErrInvalid
	}
	req.Machine = m.ID
	req.Path, err = folderPath(req.Path)
	if err != nil {
		return empty, err
	}
	if !m.Online {
		return empty, errs.ErrUnavailable
	}
	return ReadFile(ctx, m.ID, req)
}

func MachineGitStatus(ctx context.Context, a model.Actor, machineID string, req protocol.GitStatusRequest) (protocol.GitStatusResult, error) {
	var empty protocol.GitStatusResult
	if err := requireHuman(a); err != nil {
		return empty, err
	}
	m, err := model.Read.GetMachine(ctx, machineID)
	if err != nil {
		return empty, err
	}
	if err := owned(a, m.OwnerID); err != nil {
		return empty, err
	}
	if m.State != model.MachineApproved {
		return empty, errs.ErrForbidden
	}
	if len(req.Path) > 4096 {
		return empty, errs.ErrInvalid
	}
	req.Path, err = folderPath(req.Path)
	if err != nil {
		return empty, err
	}
	if !m.Online {
		return empty, errs.ErrUnavailable
	}
	return GitStatus(ctx, m.ID, req)
}

func MachineGitDiff(ctx context.Context, a model.Actor, machineID string, req protocol.GitDiffRequest) (protocol.GitDiffResult, error) {
	var empty protocol.GitDiffResult
	if err := requireHuman(a); err != nil {
		return empty, err
	}
	m, err := model.Read.GetMachine(ctx, machineID)
	if err != nil {
		return empty, err
	}
	if err := owned(a, m.OwnerID); err != nil {
		return empty, err
	}
	if m.State != model.MachineApproved {
		return empty, errs.ErrForbidden
	}
	if len(req.Path) > 4096 || len(req.File) > 4096 {
		return empty, errs.ErrInvalid
	}
	req.Path, err = folderPath(req.Path)
	if err != nil {
		return empty, err
	}
	if !m.Online {
		return empty, errs.ErrUnavailable
	}
	return GitDiff(ctx, m.ID, req)
}

func prepareLSPMachine(ctx context.Context, a model.Actor, machineID, rawPath string, line, character int) (string, string, error) {
	if err := requireHuman(a); err != nil {
		return "", "", err
	}
	m, err := model.Read.GetMachine(ctx, machineID)
	if err != nil {
		return "", "", err
	}
	if err := owned(a, m.OwnerID); err != nil {
		return "", "", err
	}
	if m.State != model.MachineApproved {
		return "", "", errs.ErrForbidden
	}
	if len(rawPath) > 4096 || line < 0 || character < 0 {
		return "", "", errs.ErrInvalid
	}
	path, err := folderPath(rawPath)
	if err != nil {
		return "", "", err
	}
	if !m.Online {
		return "", "", errs.ErrUnavailable
	}
	return m.ID, path, nil
}

// MachineLSPDefinition validates access and queries go-to-definition on a machine.
func MachineLSPDefinition(ctx context.Context, a model.Actor, machineID string, req protocol.LSPPositionRequest) (protocol.LSPLocationsResult, error) {
	var empty protocol.LSPLocationsResult
	id, path, err := prepareLSPMachine(ctx, a, machineID, req.Path, req.Line, req.Character)
	if err != nil {
		return empty, err
	}
	req.Path = path
	return LSPDefinition(ctx, id, req)
}

// MachineLSPReferences validates access and queries symbol references on a machine.
func MachineLSPReferences(ctx context.Context, a model.Actor, machineID string, req protocol.LSPPositionRequest) (protocol.LSPLocationsResult, error) {
	var empty protocol.LSPLocationsResult
	id, path, err := prepareLSPMachine(ctx, a, machineID, req.Path, req.Line, req.Character)
	if err != nil {
		return empty, err
	}
	req.Path = path
	return LSPReferences(ctx, id, req)
}

// MachineLSPImplementation validates access and queries symbol implementations on a machine.
func MachineLSPImplementation(ctx context.Context, a model.Actor, machineID string, req protocol.LSPPositionRequest) (protocol.LSPLocationsResult, error) {
	var empty protocol.LSPLocationsResult
	id, path, err := prepareLSPMachine(ctx, a, machineID, req.Path, req.Line, req.Character)
	if err != nil {
		return empty, err
	}
	req.Path = path
	return LSPImplementation(ctx, id, req)
}

// MachineLSPHover validates access and queries hover documentation on a machine.
func MachineLSPHover(ctx context.Context, a model.Actor, machineID string, req protocol.LSPPositionRequest) (protocol.LSPHoverResult, error) {
	var empty protocol.LSPHoverResult
	id, path, err := prepareLSPMachine(ctx, a, machineID, req.Path, req.Line, req.Character)
	if err != nil {
		return empty, err
	}
	req.Path = path
	return LSPHover(ctx, id, req)
}

// MachineLSPSymbols validates access and queries document symbols on a machine.
func MachineLSPSymbols(ctx context.Context, a model.Actor, machineID string, req protocol.LSPDocumentRequest) (protocol.LSPSymbolsResult, error) {
	var empty protocol.LSPSymbolsResult
	id, path, err := prepareLSPMachine(ctx, a, machineID, req.Path, 0, 0)
	if err != nil {
		return empty, err
	}
	req.Path = path
	return LSPSymbols(ctx, id, req)
}

// MachineLSPDiagnostics validates access and queries file diagnostics on a machine.
func MachineLSPDiagnostics(ctx context.Context, a model.Actor, machineID string, req protocol.LSPDocumentRequest) (protocol.LSPDiagnosticsResult, error) {
	var empty protocol.LSPDiagnosticsResult
	id, path, err := prepareLSPMachine(ctx, a, machineID, req.Path, 0, 0)
	if err != nil {
		return empty, err
	}
	req.Path = path
	return LSPDiagnostics(ctx, id, req)
}
