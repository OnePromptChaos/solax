package service_test

import (
	"context"
	"testing"

	"github.com/austiecodes/solax/internal/server/model"
	"github.com/austiecodes/solax/internal/server/service"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
	"github.com/austiecodes/solax/pkg/protocol"
)

func TestSessionResetClearsPersistedResumeID(t *testing.T) {
	env := newEnv(t)
	ctx := context.Background()
	machine := env.machine(t, "host", 'a', botDef{Name: "router", Runtime: protocol.KindAgy})
	ag, err := model.Read.GetBotByName(ctx, machine.ID, "router")
	if err != nil {
		t.Fatal(err)
	}
	const id string = "ses_reset"
	ref := protocol.SessionRef{Kind: protocol.KindAgy, NativeID: "old-history"}
	if err := model.Write.SaveSession(ctx, model.SaveSessionParams{
		ID: id, TargetKind: protocol.TargetBot, BotID: model.OptionalID(ag.ID), MachineID: ag.MachineID, Runtime: ag.Runtime, Ref: model.SessionRef{SessionRef: &ref}, Live: true, State: protocol.SessionIdle,
	}); err != nil {
		t.Fatal(err)
	}
	ev := protocol.NewEvent("", protocol.Lifecycle{Kind: protocol.LifecycleReset, Ref: &protocol.SessionRef{Kind: protocol.KindAgy}}.Update())
	ev.SessionID, ev.Seq = acp.SessionID(id), 1
	if err := service.SessionEvent(ctx, machine.ID, ev); err != nil {
		t.Fatal(err)
	}
	got, err := model.Read.GetSession(ctx, id)
	if err != nil || got.Ref.SessionRef == nil || got.Ref.NativeID != "" {
		t.Fatalf("reset ref = %+v, %v", got.Ref, err)
	}
}
