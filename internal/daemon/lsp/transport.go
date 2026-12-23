package lsp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
)

const (
	maxMessageBytes      = 64 << 20
	rpcErrMethodNotFound = -32601
)

// ErrClientClosed reports that the language server transport has closed.
var ErrClientClosed = errors.New("language server closed")

type rpcError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
}

func (e *rpcError) Error() string {
	return fmt.Sprintf("lsp rpc error %d: %s", e.Code, e.Message)
}

func isMethodNotFound(err error) bool {
	var re *rpcError
	return errors.As(err, &re) && re.Code == rpcErrMethodNotFound
}

type rpcEnvelope struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcRequestMsg struct {
	JSONRPC string `json:"jsonrpc"`
	ID      int64  `json:"id"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

type rpcNotificationMsg struct {
	JSONRPC string `json:"jsonrpc"`
	Method  string `json:"method"`
	Params  any    `json:"params,omitempty"`
}

type rpcSuccessReply struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result"`
}

type rpcErrorReply struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Error   *rpcError       `json:"error"`
}

type rpcResult struct {
	result json.RawMessage
	err    error
}

type notificationHandler func(method string, params json.RawMessage)
type requestHandler func(ctx context.Context, method string, params json.RawMessage) (any, *rpcError)

// transport implements framed JSON-RPC 2.0 messaging over stdio streams.
type transport struct {
	rc      io.ReadCloser
	r       *bufio.Reader
	w       io.WriteCloser
	writeMu sync.Mutex

	nextID    atomic.Int64
	pendingMu sync.Mutex
	pending   map[int64]chan rpcResult

	onNotification notificationHandler
	onRequest      requestHandler

	ctx       context.Context
	cancel    context.CancelFunc
	closed    chan struct{}
	closeOnce sync.Once
	wOnce     sync.Once
	rOnce     sync.Once
	errMu     sync.Mutex
	closeErr  error
}

func newTransport(r io.ReadCloser, w io.WriteCloser, onNotification notificationHandler, onRequest requestHandler) *transport {
	ctx, cancel := context.WithCancel(context.Background())
	t := &transport{
		rc:             r,
		r:              bufio.NewReaderSize(r, 64<<10),
		w:              w,
		pending:        make(map[int64]chan rpcResult),
		onNotification: onNotification,
		onRequest:      onRequest,
		ctx:            ctx,
		cancel:         cancel,
		closed:         make(chan struct{}),
	}
	go t.readLoop()
	return t
}

// Done closes when the transport stops reading from the server.
func (t *transport) Done() <-chan struct{} {
	return t.closed
}

// Call sends a JSON-RPC request and waits for the matching response.
func (t *transport) Call(ctx context.Context, method string, params any, out any) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	id := t.nextID.Add(1)
	ch := make(chan rpcResult, 1)

	t.pendingMu.Lock()
	if t.pending == nil {
		t.pendingMu.Unlock()
		return t.getCloseErr()
	}
	t.pending[id] = ch
	t.pendingMu.Unlock()

	body, err := json.Marshal(rpcRequestMsg{
		JSONRPC: "2.0",
		ID:      id,
		Method:  method,
		Params:  params,
	})
	if err != nil {
		t.removePending(id)
		return fmt.Errorf("marshal %s request: %w", method, err)
	}
	if err := t.writeMessage(body); err != nil {
		t.removePending(id)
		return fmt.Errorf("%w: write %s: %v", ErrClientClosed, method, err)
	}

	select {
	case res := <-ch:
		if res.err != nil {
			return res.err
		}
		if out != nil && len(res.result) > 0 && !bytes.Equal(bytes.TrimSpace(res.result), []byte("null")) {
			if err := json.Unmarshal(res.result, out); err != nil {
				return fmt.Errorf("decode %s response: %w", method, err)
			}
		}
		return nil
	case <-t.closed:
		return t.getCloseErr()
	case <-ctx.Done():
		t.removePending(id)
		// Send a best-effort cancel notification without blocking cancellation.
		select {
		case <-t.closed:
		default:
			go func() {
				_ = t.Notify("$/cancelRequest", map[string]any{"id": id})
			}()
		}
		return ctx.Err()
	}
}

// Notify sends a JSON-RPC notification that expects no response.
func (t *transport) Notify(method string, params any) error {
	select {
	case <-t.closed:
		return t.getCloseErr()
	default:
	}
	body, err := json.Marshal(rpcNotificationMsg{
		JSONRPC: "2.0",
		Method:  method,
		Params:  params,
	})
	if err != nil {
		return fmt.Errorf("marshal %s notification: %w", method, err)
	}
	if err := t.writeMessage(body); err != nil {
		return fmt.Errorf("%w: write %s: %v", ErrClientClosed, method, err)
	}
	return nil
}

// Close closes the writer stream and wakes all pending callers.
func (t *transport) Close() error {
	t.fail(ErrClientClosed)
	var err error
	t.wOnce.Do(func() {
		t.writeMu.Lock()
		err = t.w.Close()
		t.writeMu.Unlock()
	})
	return err
}

// closeReader closes the underlying reader stream once.
func (t *transport) closeReader() {
	t.rOnce.Do(func() {
		if t.rc != nil {
			_ = t.rc.Close()
		}
	})
}

func (t *transport) readLoop() {
	defer t.closeReader()
	for {
		body, err := readFramedMessage(t.r)
		if err != nil {
			t.fail(fmt.Errorf("%w: %v", ErrClientClosed, err))
			return
		}
		var msg rpcEnvelope
		if err := json.Unmarshal(body, &msg); err != nil {
			continue
		}
		t.dispatch(msg)
	}
}

func (t *transport) dispatch(msg rpcEnvelope) {
	hasID := len(msg.ID) > 0 && !bytes.Equal(bytes.TrimSpace(msg.ID), []byte("null"))

	// Response to a client request.
	if msg.Method == "" && hasID {
		id, err := strconv.ParseInt(strings.TrimSpace(string(msg.ID)), 10, 64)
		if err != nil {
			return
		}
		ch := t.removePending(id)
		if ch == nil {
			return
		}
		res := rpcResult{result: msg.Result}
		if msg.Error != nil {
			res.err = msg.Error
		}
		ch <- res
		return
	}

	// Server-to-client request.
	if msg.Method != "" && hasID {
		id := json.RawMessage(bytes.Clone(msg.ID))
		params := json.RawMessage(bytes.Clone(msg.Params))
		go t.handleServerRequest(id, msg.Method, params)
		return
	}

	// Server-to-client notification.
	if msg.Method != "" && t.onNotification != nil {
		t.onNotification(msg.Method, msg.Params)
	}
}

func (t *transport) handleServerRequest(id json.RawMessage, method string, params json.RawMessage) {
	var result any
	var rpcErr *rpcError
	if t.onRequest != nil {
		result, rpcErr = t.onRequest(t.ctx, method, params)
	}
	var body []byte
	var err error
	if rpcErr != nil {
		body, err = json.Marshal(rpcErrorReply{JSONRPC: "2.0", ID: id, Error: rpcErr})
	} else {
		body, err = json.Marshal(rpcSuccessReply{JSONRPC: "2.0", ID: id, Result: result})
	}
	if err != nil {
		return
	}
	_ = t.writeMessage(body)
}

func (t *transport) writeMessage(body []byte) error {
	header := fmt.Sprintf("Content-Length: %d\r\n\r\n", len(body))
	var buf bytes.Buffer
	buf.Grow(len(header) + len(body))
	buf.WriteString(header)
	buf.Write(body)

	t.writeMu.Lock()
	defer t.writeMu.Unlock()
	_, err := t.w.Write(buf.Bytes())
	return err
}

func (t *transport) removePending(id int64) chan rpcResult {
	t.pendingMu.Lock()
	defer t.pendingMu.Unlock()
	if t.pending == nil {
		return nil
	}
	ch, ok := t.pending[id]
	if ok {
		delete(t.pending, id)
	}
	return ch
}

func (t *transport) fail(err error) {
	t.closeOnce.Do(func() {
		if err == nil {
			err = ErrClientClosed
		}
		t.errMu.Lock()
		t.closeErr = err
		t.errMu.Unlock()

		t.cancel()

		t.pendingMu.Lock()
		pending := t.pending
		t.pending = nil
		t.pendingMu.Unlock()

		for _, ch := range pending {
			ch <- rpcResult{err: err}
		}
		close(t.closed)
	})
}

func (t *transport) getCloseErr() error {
	t.errMu.Lock()
	defer t.errMu.Unlock()
	if t.closeErr != nil {
		return t.closeErr
	}
	return ErrClientClosed
}

// readFramedMessage reads one Content-Length framed JSON-RPC payload.
func readFramedMessage(r *bufio.Reader) ([]byte, error) {
	contentLength := -1
	sawHeader := false

	for {
		line, err := r.ReadString('\n')
		if err != nil {
			if errors.Is(err, io.EOF) && !sawHeader && line == "" {
				return nil, io.EOF
			}
			return nil, err
		}
		trimmed := strings.TrimRight(line, "\r\n")
		if trimmed == "" {
			if !sawHeader {
				// Ignore stray blank lines between frames.
				continue
			}
			break
		}
		sawHeader = true
		colon := strings.IndexByte(trimmed, ':')
		if colon <= 0 {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(trimmed[:colon]))
		val := strings.TrimSpace(trimmed[colon+1:])
		if key == "content-length" {
			n, err := strconv.Atoi(val)
			if err != nil || n < 0 || n > maxMessageBytes {
				return nil, fmt.Errorf("invalid Content-Length %q", val)
			}
			contentLength = n
		}
	}

	if contentLength < 0 {
		return nil, errors.New("missing Content-Length header")
	}
	body := make([]byte, contentLength)
	if _, err := io.ReadFull(r, body); err != nil {
		return nil, err
	}
	return body, nil
}
