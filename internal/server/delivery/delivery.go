package delivery

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/austiecodes/solax/internal/acprpc"
	"github.com/austiecodes/solax/internal/server/hub"
	"github.com/austiecodes/solax/internal/server/service"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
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
	inFlight map[string]bool
	again    map[string]bool
	starting map[string]bool
	restart  map[string]bool
}

func New(h *hub.Hub, log *slog.Logger) *Loop {
	return &Loop{
		hub:      h,
		log:      log,
		wake:     make(chan struct{}, 1),
		inFlight: map[string]bool{},
		again:    map[string]bool{},
		starting: map[string]bool{},
		restart:  map[string]bool{},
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
	var agents []string
	starts := map[string][]service.Delivery{}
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

func (l *Loop) start(ctx context.Context, agentID string, ds []service.Delivery) {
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

func (l *Loop) claim(sid string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.inFlight[sid] {
		l.again[sid] = true
		return false
	}
	l.inFlight[sid] = true
	return true
}

func (l *Loop) finish(sid string) (again bool) {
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
		err := l.hub.Start(ectx, d.MachineID, *d.Ensure)
		cancel()
		if err != nil {
			failure, ok := errors.AsType[*acprpc.Error](err)
			if !ok {
				log.Warn("delivery: session setup failed", "err", err)
				return outcomeWait
			}
			if failure.Code == acprpc.AgentBusy {
				return outcomeBusy
			}
			log.Warn("delivery: session did not start", "err", err)
			_ = service.DeliveryFailed(ctx, d.SessionID, "session did not start: "+failure.Message)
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
	if err := l.hub.Prompt(dctx, d.MachineID, d.Input); err != nil {
		failure, ok := errors.AsType[*acprpc.Error](err)
		if !ok {
			log.Warn("delivery: prompt not sent", "err", err)
			return outcomeWait
		}
		if failure.Code == acp.ErrorCodeResourceNotFound {
			_ = service.SessionLost(ctx, d.SessionID)
			return outcomeRetry
		}
		log.Warn("delivery: input rejected", "err", err)
		_ = service.DeliveryFailed(ctx, d.SessionID, "input rejected: "+failure.Message)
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
