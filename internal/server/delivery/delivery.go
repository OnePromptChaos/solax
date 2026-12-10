package delivery

import (
	"context"
	"encoding/json"
	"log/slog"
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

type outcome uint8

const (
	outcomeWait outcome = iota
	outcomeBusy
	outcomeDelivered
	outcomeRetry
	outcomeFailed
)

type Loop struct {
	hub  *hub.Hub
	log  *slog.Logger
	wake chan struct{}

	mu       sync.Mutex
	inFlight map[model.ID]bool
	again    map[model.ID]bool
	starting map[model.ID]bool
	restart  map[model.ID]bool
}

func New(h *hub.Hub, log *slog.Logger) *Loop {
	return &Loop{
		hub:      h,
		log:      log,
		wake:     make(chan struct{}, 1),
		inFlight: map[model.ID]bool{},
		again:    map[model.ID]bool{},
		starting: map[model.ID]bool{},
		restart:  map[model.ID]bool{},
	}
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
	var agents []model.ID
	starts := map[model.ID][]service.Delivery{}
	for _, d := range ds {
		if d.Ensure == nil {
			l.send(ctx, d)
			continue
		}
		if _, ok := starts[d.AgentID]; !ok {
			agents = append(agents, d.AgentID)
		}
		starts[d.AgentID] = append(starts[d.AgentID], d)
	}
	for _, id := range agents {
		l.start(ctx, id, starts[id])
	}
}

func (l *Loop) send(ctx context.Context, d service.Delivery) {
	if !l.claim(d.SessionID) {
		return
	}
	go func() {
		out := l.deliver(ctx, d)
		if l.finish(d.SessionID) || out == outcomeDelivered || out == outcomeRetry {
			l.Kick()
		}
	}()
}

func (l *Loop) start(ctx context.Context, agentID model.ID, ds []service.Delivery) {
	l.mu.Lock()
	if l.starting[agentID] {
		l.restart[agentID] = true
		l.mu.Unlock()
		return
	}
	var queue []service.Delivery
	for _, d := range ds {
		if l.inFlight[d.SessionID] {
			l.again[d.SessionID] = true
			continue
		}
		l.inFlight[d.SessionID] = true
		queue = append(queue, d)
	}
	if len(queue) == 0 {
		l.mu.Unlock()
		return
	}
	l.starting[agentID] = true
	l.mu.Unlock()
	go func() {
		kick := false
		for i, d := range queue {
			out := l.deliver(ctx, d)
			kick = kick || out == outcomeDelivered || out == outcomeRetry
			if out == outcomeBusy {
				for _, rest := range queue[i:] {
					kick = l.finish(rest.SessionID) || kick
				}
				break
			}
			kick = l.finish(d.SessionID) || kick
		}
		l.mu.Lock()
		kick = kick || l.restart[agentID]
		delete(l.restart, agentID)
		delete(l.starting, agentID)
		l.mu.Unlock()
		if kick {
			l.Kick()
		}
	}()
}

func (l *Loop) claim(sid model.ID) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.inFlight[sid] {
		l.again[sid] = true
		return false
	}
	l.inFlight[sid] = true
	return true
}

func (l *Loop) finish(sid model.ID) (again bool) {
	l.mu.Lock()
	again = l.again[sid]
	delete(l.again, sid)
	delete(l.inFlight, sid)
	l.mu.Unlock()
	return again
}

func (l *Loop) deliver(ctx context.Context, d service.Delivery) outcome {
	log := l.log.With("session", d.SessionID, "machine", d.MachineID)
	if ok, err := service.Claim(ctx, d); !ok {
		if err != nil {
			log.Warn("delivery: claim failed", "err", err)
		}
		return outcomeWait
	}
	if d.Ensure != nil {
		ectx, cancel := context.WithTimeout(ctx, ensureTimeout)
		ack, err := l.hub.Send(ectx, d.MachineID, envelope(protocol.TypeSessionEnsure, d.Ensure))
		cancel()
		if err != nil {
			log.Warn("delivery: ensure not sent", "err", err)
			return outcomeWait
		}
		if !ack.OK {
			if ack.Code == protocol.AckAgentBusy {
				log.Debug("delivery: agent busy; task stays queued", "agent", d.Ensure.Agent)
				return outcomeBusy
			}
			log.Warn("delivery: session did not start", "err", ack.Error)
			_ = service.DeliveryFailed(ctx, d.SessionID, "session did not start: "+ack.Error)
			return outcomeFailed
		}
	}
	if held, err := service.Held(ctx, d); !held {
		if err != nil {
			log.Warn("delivery: claim check failed", "err", err)
			return outcomeWait
		}
		log.Debug("delivery: inputs were stopped before delivery")
		return outcomeRetry
	}
	dctx, cancel := context.WithTimeout(ctx, deliverTimeout)
	defer cancel()
	ack, err := l.hub.Send(dctx, d.MachineID, envelope(protocol.TypeSessionDeliver, protocol.SessionDeliver{
		SessionID: string(d.SessionID), Input: d.Input,
	}))
	if err != nil {
		log.Warn("delivery: deliver not sent", "err", err)
		return outcomeWait
	}
	if !ack.OK && ack.Code == protocol.AckUnknownSession {
		log.Info("delivery: session is gone on the machine; starting it again")
		_ = service.SessionLost(ctx, d.SessionID)
		return outcomeRetry
	}
	if !ack.OK {
		log.Warn("delivery: input rejected", "err", ack.Error)
		_ = service.DeliveryFailed(ctx, d.SessionID, "input rejected: "+ack.Error)
		return outcomeFailed
	}
	stopped, err := service.Delivered(ctx, d)
	if err != nil {
		log.Warn("delivery: record failed", "err", err)
		return outcomeWait
	}
	if stopped {
		log.Info("delivery: inputs were stopped on the way; interrupting the turn")
		if err := service.SendInterrupt(dctx, d.MachineID, d.SessionID); err != nil {
			log.Warn("delivery: interrupt failed", "err", err)
		}
	}
	return outcomeDelivered
}

func envelope(t protocol.MessageType, v any) protocol.Envelope {
	b, _ := json.Marshal(v)
	return protocol.Envelope{Type: t, Payload: b}
}
