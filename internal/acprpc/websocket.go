package acprpc

import (
	"errors"
	"time"

	"github.com/gorilla/websocket"
)

func NewWebSocket(ws *websocket.Conn) *Peer {
	return NewWebSocketWithDeadline(ws, nil)
}

func NewWebSocketWithDeadline(ws *websocket.Conn, readTimeout func() time.Duration) *Peer {
	ws.SetReadLimit(maxFrameSize)
	return newPeer(func() ([]byte, error) {
		if readTimeout != nil {
			if d := readTimeout(); d > 0 {
				_ = ws.SetReadDeadline(time.Now().Add(d))
			}
		}
		kind, data, err := ws.ReadMessage()
		if err == nil && kind != websocket.TextMessage {
			return nil, errors.New("expected an ACP text frame")
		}
		return data, err
	}, func(data []byte) error {
		if err := ws.SetWriteDeadline(time.Now().Add(15 * time.Second)); err != nil {
			return err
		}
		return ws.WriteMessage(websocket.TextMessage, data)
	})
}
