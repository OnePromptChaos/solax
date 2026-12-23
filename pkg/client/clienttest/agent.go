package clienttest

import (
	"context"
	"encoding/json/jsontext"
	"net/http"

	"github.com/coder/websocket"

	"github.com/austiecodes/solax/internal/acprpc"
	acp "github.com/austiecodes/solax/pkg/acp/v2"
)

type Connection struct {
	*acprpc.Peer
	Close func() error
}

type Agent struct {
	Connected func(*Connection)
	Call      func(ctx context.Context, conn *Connection, method string, params jsontext.Value) (any, error)
	Notify    func(method string, params jsontext.Value) error
}

func (a Agent) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		InsecureSkipVerify: true,
		CompressionMode:    websocket.CompressionContextTakeover,
	})
	if err != nil {
		return
	}
	defer ws.CloseNow()
	conn := &Connection{acprpc.NewWebSocket(ws), ws.CloseNow}
	if a.Connected != nil {
		a.Connected(conn)
	}
	_ = conn.Serve(r.Context(), func(ctx context.Context, m acprpc.Message) (any, *acprpc.Error) {
		out, err := a.Call(ctx, conn, m.Method, m.Params)
		if err != nil {
			return nil, &acprpc.Error{Code: acp.ErrorCodeInvalidParams, Message: err.Error()}
		}
		return out, nil
	}, func(m acprpc.Message) error {
		if a.Notify != nil {
			return a.Notify(m.Method, m.Params)
		}
		return nil
	})
}
