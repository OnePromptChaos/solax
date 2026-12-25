package acprpc

import (
	"context"
	"errors"
	"time"

	"github.com/coder/websocket"
)

func NewWebSocket(ws *websocket.Conn) *Peer {
	ws.SetReadLimit(maxFrameSize)
	return newPeer(func(ctx context.Context) ([]byte, error) {
		kind, data, err := ws.Read(ctx)
		if err == nil && kind != websocket.MessageText {
			return nil, errors.New("expected an ACP text frame")
		}
		return data, err
	}, func(ctx context.Context, data []byte) error {
		writeCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		return ws.Write(writeCtx, websocket.MessageText, data)
	})
}
