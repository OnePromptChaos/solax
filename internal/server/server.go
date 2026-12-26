package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/austiecodes/solax/internal/auth"
	"github.com/austiecodes/solax/internal/errs"
	"github.com/austiecodes/solax/internal/server/delivery"
	"github.com/austiecodes/solax/internal/server/desktop"
	"github.com/austiecodes/solax/internal/server/hub"
	"github.com/austiecodes/solax/internal/server/model"
	"github.com/austiecodes/solax/internal/server/router"
	"github.com/austiecodes/solax/internal/server/service"
	"github.com/austiecodes/solax/internal/server/workflow"
)

type Config struct {
	Addr   string
	DBPath string
	Secret []byte
}

func Init(ctx context.Context, cfg Config, clientName string) (string, error) {
	return initClient(ctx, cfg, clientName, false)
}

func RecoverInit(ctx context.Context, cfg Config, clientName string) (string, error) {
	return initClient(ctx, cfg, clientName, true)
}

func initClient(ctx context.Context, cfg Config, clientName string, recoverOwner bool) (string, error) {
	store, err := model.Open(ctx, cfg.DBPath)
	if err != nil {
		return "", err
	}
	defer store.Close()
	a := auth.New(store, cfg.Secret)
	svc := service.New(store, a, nil)
	owner, err := svc.InitOwner(ctx)
	if err != nil && !(recoverOwner && errors.Is(err, errs.ErrConflict)) {
		return "", err
	}
	token, _, err := a.CreateClient(ctx, owner.ID, clientName)
	return token, err
}

type App struct {
	Handler http.Handler
	Store   *model.Store
	Auth    *auth.Auth
	Service *service.Service
	Hub     *hub.Hub
	Desktop *desktop.Server
	Runner  *workflow.Runner
	loop    *delivery.Loop
	log     *slog.Logger
}

func New(store *model.Store, secret []byte, log *slog.Logger) *App {
	authenticator := auth.New(store, secret)
	h := hub.New(authenticator, log)
	svc := service.New(store, authenticator, h)
	d := desktop.New(svc, store)
	loop := delivery.New(svc, h, log)
	runner := workflow.New(svc, store, log)

	h.SetCallbacks(hub.Callbacks{
		Connected:       svc.MachineConnected,
		Disconnected:    svc.MachineDisconnected,
		Heartbeat:       svc.Heartbeat,
		SessionEvent:    svc.SessionEvent,
		RuntimesChanged: svc.RuntimesChanged,
	})
	svc.SetHooks(service.Hooks{
		Publish:       d.Publish,
		Wake:          loop.Kick,
		CheckWorkflow: runner.Check,
		RunWorkflow:   runner.Start,
		StopWorkflow:  runner.Stop,
		WakeWorkflow:  runner.Wake,
	})

	return &App{
		Handler: router.New(authenticator, svc, h, d),
		Store:   store,
		Auth:    authenticator,
		Service: svc,
		Hub:     h,
		Desktop: d,
		Runner:  runner,
		loop:    loop,
		log:     log,
	}
}

func (a *App) Close() {
	a.Desktop.Close()
	a.Hub.Close()
	a.Runner.Close()
}

func (a *App) Start(ctx context.Context, errc chan<- error) {
	go func() { errc <- a.loop.Run(ctx) }()
	if err := a.Runner.Resume(ctx); err != nil {
		a.log.Error("workflow: resume", "err", err)
	}
}

func Serve(ctx context.Context, cfg Config, ln net.Listener, log *slog.Logger) error {
	store, err := model.Open(ctx, cfg.DBPath)
	if err != nil {
		ln.Close()
		return err
	}
	defer store.Close()
	app := New(store, cfg.Secret, log)
	srv := &http.Server{Handler: app.Handler, ReadHeaderTimeout: 10 * time.Second}

	errc := make(chan error, 4)
	app.Start(ctx, errc)
	go func() {
		log.Info("listening", "addr", ln.Addr().String())
		if err := srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
			errc <- err
		}
	}()
	err = nil
	select {
	case <-ctx.Done():
	case err = <-errc:
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	err = errors.Join(err, srv.Shutdown(shutdown))
	app.Close()
	return err
}

func LoadSecret(env, file string) ([]byte, error) {
	if env != "" {
		return []byte(env), nil
	}
	if b, err := os.ReadFile(file); err == nil && len(b) >= 32 {
		return b, nil
	}
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return nil, err
	}
	secret := []byte(hex.EncodeToString(raw[:]))
	return secret, os.WriteFile(file, secret, 0o600)
}
