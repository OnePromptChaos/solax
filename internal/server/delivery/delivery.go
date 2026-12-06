package delivery

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/austiecodes/solax/internal/server/hub"
	"github.com/austiecodes/solax/internal/server/model"
	"github.com/austiecodes/solax/internal/server/service"
	"github.com/austiecodes/solax/pkg/protocol"
)

const (
	tick           = 5 * time.Second
	ensureTimeout  = 2 * time.Minute
	deliverTimeout = 30 * time.Second
)

const unknownSession = "unknown session"

type Loop struct {
	hub  *hub.Hub
	log  *slog.Logger
	wake chan struct{}

	mu       sync.Mutex
	inFlight map[model.ID]bool
}

func New(h *hub.Hub, log *slog.Logger) *Loop {
	return &Loop{hub: h, log: log, wake: make(chan struct{}, 1), inFlight: map[model.ID]bool{}}
}

func (l *Loop) Kick() {
	select {
	case l.wake <- struct{}{}:
	default:
	}
}

func (l *Loop) Run(ctx context.Context) error {
	t := time.NewTicker(tick)
	defer t.Stop()
	for {
		l.pass(ctx)
		select {
		case <-ctx.Done():
			return nil
		case <-l.wake:
		case <-t.C:
		}
	}
}

func (l *Loop) pass(ctx context.Context) {
	ds, err := service.PendingDeliveries(ctx)
	if err != nil {
		l.log.Warn("delivery: plan failed", "err", err)
		return
	}
	for _, d := range ds {
		l.mu.Lock()
		busy := l.inFlight[d.SessionID]
		l.inFlight[d.SessionID] = true
		l.mu.Unlock()
		if busy {
			continue
		}
		go func() {
			l.deliver(ctx, d)
			l.mu.Lock()
			delete(l.inFlight, d.SessionID)
			l.mu.Unlock()
			l.Kick()
		}()
	}
}

func (l *Loop) deliver(ctx context.Context, d service.Delivery) {
	log := l.log.With("session", d.SessionID, "machine", d.MachineID)
	if ok, err := service.Claim(ctx, d); !ok {
		if err != nil {
			log.Warn("delivery: claim failed", "err", err)
		}
		return
	}
	if d.Ensure != nil {
		ectx, cancel := context.WithTimeout(ctx, ensureTimeout)
		ack, err := l.hub.Send(ectx, d.MachineID, envelope(protocol.TypeSessionEnsure, d.Ensure))
		cancel()
		if err != nil {
			log.Warn("delivery: ensure not sent", "err", err)
			return
		}
		if !ack.OK {
			log.Warn("delivery: session did not start", "err", ack.Error)
			_ = service.DeliveryFailed(ctx, d.SessionID, "session did not start: "+ack.Error)
			return
		}
	}
	dctx, cancel := context.WithTimeout(ctx, deliverTimeout)
	defer cancel()
	ack, err := l.hub.Send(dctx, d.MachineID, envelope(protocol.TypeSessionDeliver, protocol.SessionDeliver{
		SessionID: string(d.SessionID), Input: d.Input,
	}))
	if err != nil {
		log.Warn("delivery: deliver not sent", "err", err)
		return
	}
	if !ack.OK && strings.Contains(ack.Error, unknownSession) {
		log.Info("delivery: session is gone on the machine; starting it again")
		_ = service.SessionLost(ctx, d.SessionID)
		return
	}
	if !ack.OK {
		log.Warn("delivery: input rejected", "err", ack.Error)
		_ = service.DeliveryFailed(ctx, d.SessionID, "input rejected: "+ack.Error)
		return
	}
	if err := service.Delivered(ctx, d); err != nil {
		log.Warn("delivery: record failed", "err", err)
	}
}

func envelope(t protocol.MessageType, v any) protocol.Envelope {
	b, _ := json.Marshal(v)
	return protocol.Envelope{Type: t, Payload: b}
}
