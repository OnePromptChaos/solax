package acprpc

import (
	"context"
	"errors"
	"time"

	"github.com/coder/websocket"
)

func NewWebSocket(ws *websocket.Conn) *Peer {
	return NewWebSocketWithDeadline(ws, nil)
}

func NewWebSocketWithDeadline(ws *websocket.Conn, readTimeout func() time.Duration) *Peer {
	ws.SetReadLimit(maxFrameSize)
	return newPeer(func(ctx context.Context) ([]byte, error) {
		readCtx := ctx
		var cancel context.CancelFunc
		if readTimeout != nil {
			if d := readTimeout(); d > 0 {
				readCtx, cancel = context.WithTimeout(ctx, d)
				defer cancel()
			}
		}
		kind, data, err := ws.Read(readCtx)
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
